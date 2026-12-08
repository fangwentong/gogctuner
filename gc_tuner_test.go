package gogctuner

import (
	"math"
	"testing"
)

// func getGOGC(previousGOGC int , memoryLimitInPercent, memPercent float64) int {
type GetGOGCTestCase struct {
	MemoryLimitInPercent float64
	TotalSize            uint64
	LiveSize             float64
	ExpectedGOGC         int
}

func TestGetGOGCBasics(t *testing.T) {
	cases := []GetGOGCTestCase{
		{
			MemoryLimitInPercent: 40,
			TotalSize:            10000,
			LiveSize:             6000,
			ExpectedGOGC:         int(math.Max(58, minGOGCValue)),
		},
		{
			MemoryLimitInPercent: 40,
			TotalSize:            10000,
			LiveSize:             9000,
			ExpectedGOGC:         minGOGCValue,
		},
		{
			MemoryLimitInPercent: 80,
			TotalSize:            10000,
			LiveSize:             1000,
			ExpectedGOGC:         700,
		},
		{
			MemoryLimitInPercent: 80,
			TotalSize:            10000,
			LiveSize:             3000,
			ExpectedGOGC:         166,
		},
	}
	for i, _ := range cases {
		result := getGOGC(cases[i].MemoryLimitInPercent, cases[i].TotalSize, cases[i].LiveSize, goGCNoLimit)
		if result != cases[i].ExpectedGOGC {
			t.Errorf("Failed Test Case #%v - Expected: %v Found: %v", i+1, cases[i].ExpectedGOGC, result)
		}
	}
}

func TestGcConfig(t *testing.T) {
	testGcConfigCheck(t, 0, true)
	testGcConfigCheck(t, 90, true)
	testGcConfigCheck(t, 100, true)
	testGcConfigCheck(t, 101, false)
	testGcConfigCheck(t, -1, false)
}

func testGcConfigCheck(t *testing.T, maxRamPercentage float64, expectValid bool) {
	config := Config{MaxRAMPercentage: maxRamPercentage}
	expect := "invalid"
	if expectValid {
		expect = "valid"
	}
	if config.CheckValid() == nil != expectValid {
		t.Errorf("%f for MaxRAMPercentage should be %s", maxRamPercentage, expect)
	}
}

type countLogger struct {
	errors []string
}

func (l *countLogger) Logf(format string, v ...interface{}) {}
func (l *countLogger) Errorf(format string, v ...interface{}) {
	l.errors = append(l.errors, format)
}

func TestLogDedupErrorPreventsPerGCSpam(t *testing.T) {
	logger := &countLogger{}
	h := &adaptiveGCHandler{
		configurator: staticConfigurator{config: Config{MaxRAMPercentage: 150}},
		logger:       logger,
	}
	// Repeated identical errors across multiple GC ticks should only log once.
	h.checkAndSetNextGCConfig()
	h.checkAndSetNextGCConfig()
	h.checkAndSetNextGCConfig()
	if len(logger.errors) != 1 {
		t.Fatalf("expected 1 deduplicated error log, got %d", len(logger.errors))
	}
	// After a valid config succeeds, lastErr resets so a later error logs again.
	h.configurator = staticConfigurator{config: Config{GOGC: 100}}
	h.checkAndSetNextGCConfig()
	h.configurator = staticConfigurator{config: Config{MaxRAMPercentage: 150}}
	h.checkAndSetNextGCConfig()
	if len(logger.errors) != 2 {
		t.Fatalf("expected 2 error logs after recovery+re-failure, got %d", len(logger.errors))
	}
}
