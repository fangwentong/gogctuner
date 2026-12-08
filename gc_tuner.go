package gogctuner

import (
	"fmt"
	"log"
	"reflect"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

var (
	initOnce                   sync.Once
	initError                  error
	errNoConfiguratorSpecified = fmt.Errorf("no gctuner configurator specified")
)

type (
	// Config is the configuration for adaptive GC
	Config struct {
		// GOGC is the maximum effective GOGC if specified.
		// When MaxRAMPercentage == 0, the GOGC pararameter will be set to debug.SetGCPercent.
		// If MaxRAMPercentage is set, in go1.18 and lower, gctuner dynamically adjusts GOGC(debug.SetGCPercent)
		// to meet the target memory limit, the GOGC specified here limits the maximum GOGC value.
		// In go1.19 and above, gctuner uses GOMEMLIMIT (debug.SetMemoryLimit) to meet target memory limit,
		// if GOGC is specified here, memory will be controlled by both GOGC and GOMEMLIMIT, triggering either of them will trigger GC.
		// In general, it is recommended that the user directly use MaxRAMPercentage without setting the GOGC parameter here.
		GOGC int `json:"gogc,omitempty" yaml:"gogc,omitempty"`

		// MaxRAMPercentage is the maximum memory usage, range (0, 100]
		MaxRAMPercentage float64 `json:"max_ram_percentage,omitempty" yaml:"max_ram_percentage,omitempty"`
	}

	// Configurator is an interface for configuration management
	Configurator interface {
		// GetConfig retrieves the gctuner Config
		GetConfig() (Config, error)

		// Updates is the channel of config update events, which will be triggered upon config updates.
		// It returns nil if the configurator does not support config updates.
		// The gctuner will obtain the latest config by calling GetConfig.
		Updates() <-chan interface{}
	}

	Logger interface {
		Logf(format string, v ...interface{})
		Errorf(format string, v ...interface{})
	}
)

func EnableGCTuner(options ...Option) error {
	initOnce.Do(func() {
		initError = doInit(options...)
	})
	return initError
}

type opts struct {
	logger       Logger
	configurator Configurator
}

type Option func(*opts)

// WithConfigurator sets the configurator for gctuner
func WithConfigurator(configurator Configurator) Option {
	return func(o *opts) {
		o.configurator = configurator
	}
}

// WithStaticConfig sets a static config for gctuner, which will not be updated.
func WithStaticConfig(config Config) Option {
	return func(o *opts) {
		o.configurator = staticConfigurator{config: config}
	}
}

// WithLogger sets the logger for gctuner, if not specified, a stdout logger is used by default.
func WithLogger(logger Logger) Option {
	return func(o *opts) {
		o.logger = logger
	}
}

func (c *Config) CheckValid() error {
	if c == nil {
		return nil
	}
	if c.MaxRAMPercentage < 0 || c.MaxRAMPercentage > 100 {
		return fmt.Errorf("invalid max_ram_percentage value: %f, expected range (0, 100]", c.MaxRAMPercentage)
	}
	return nil
}

func doInit(options ...Option) error {
	o := &opts{}
	for _, opt := range options {
		opt(o)
	}

	if o.logger == nil {
		o.logger = &stdLogger{}
	}

	if o.configurator == nil {
		o.logger.Errorf("error while init gctuner: %v", errNoConfiguratorSpecified)
		return errNoConfiguratorSpecified
	}

	h := &adaptiveGCHandler{
		configurator: o.configurator,
		logger:       o.logger,
		ch:           make(chan interface{}, 1),
	}
	h.Start()
	return nil
}

type adaptiveGCHandler struct {
	configurator Configurator
	logger       Logger

	prevConfig atomic.Value
	lastErr    string // deduplicates repeated error logs on GC ticks; only accessed by startup/single worker
	ch         chan interface{}
}

func (a *adaptiveGCHandler) Start() {
	a.checkAndSetNextGCConfig()
	a.installGCHook()
	go a.handleConfigTask()
	go a.withRecover(a.watchConfigUpdate)()
}

func (a *adaptiveGCHandler) installGCHook() {
	var r = &ref{}
	runtime.SetFinalizer(r, a.registerNextGCHook)
	r = nil
}

func (a *adaptiveGCHandler) logDedupError(msg string) {
	if msg == a.lastErr {
		return
	}
	a.lastErr = msg
	a.logger.Errorf("%s", msg)
}

func (a *adaptiveGCHandler) checkAndSetNextGCConfig() {
	newConfig, err := a.configurator.GetConfig()
	if err != nil {
		a.logDedupError(fmt.Sprintf("get gc config error: %v", err))
		return
	}
	if err = newConfig.CheckValid(); err != nil {
		a.logDedupError(fmt.Sprintf("check gc config error: %v", err))
		return
	}

	oldConfig, _ := a.prevConfig.Load().(Config)
	if err = setGCParameter(oldConfig, newConfig, a.logger); err != nil {
		a.logDedupError(err.Error())
		return
	}
	a.lastErr = ""
	a.prevConfig.Store(newConfig)
}

func (a *adaptiveGCHandler) watchConfigUpdate() {
	configUpdateCh := a.configurator.Updates()
	if configUpdateCh == nil {
		return
	}
	for range configUpdateCh {
		// Always notify handleConfigTask; deduplication happens on the single worker goroutine
		// so concurrent updates/reverts cannot race with prevConfig.
		select {
		case a.ch <- struct{}{}:
		default:
		}
	}
}

func (a *adaptiveGCHandler) handleConfigTask() {
	for range a.ch {
		a.withRecover(a.checkAndSetNextGCConfig)()
	}
}

func (a *adaptiveGCHandler) withRecover(func0 func()) func() {
	return func() {
		defer func() {
			if r := recover(); r != nil {
				stackStr := string(debug.Stack())
				a.logger.Errorf("%s panic: %v, stack: %s",
					runtime.FuncForPC(reflect.ValueOf(func0).Pointer()).Name(), r, stackStr)
			}
		}()
		func0()
	}
}

func (a *adaptiveGCHandler) registerNextGCHook(f *ref) {
	select {
	case a.ch <- struct{}{}:
	default:
	}
	runtime.SetFinalizer(f, a.registerNextGCHook) // Keep the object f alive for the next GC
}

type ref struct {
	holder []byte
}

type stdLogger struct{}

func (l *stdLogger) Logf(format string, v ...interface{}) {
	log.Printf(format, v...)
}

func (l *stdLogger) Errorf(format string, v ...interface{}) {
	log.Printf(format, v...)
}

type staticConfigurator struct {
	config Config
}

func (s staticConfigurator) Updates() <-chan interface{} {
	return nil
}

func (s staticConfigurator) GetConfig() (Config, error) {
	return s.config, nil
}
