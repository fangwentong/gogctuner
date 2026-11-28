//go:build !go1.19
// +build !go1.19

package gogctuner

// setGCParameter set GC parameters. Returns nil if the config was applied.
func setGCParameter(oldConfig, newConfig Config, logger Logger) error {
	return adjustGOGCByMemoryLimit(oldConfig, newConfig, logger)
}
