//go:build !go1.19
// +build !go1.19

package gogctuner

// setGCParameter set GC parameters. Returns true if the config was applied.
func setGCParameter(oldConfig, newConfig Config, logger Logger) bool {
	return adjustGOGCByMemoryLimit(oldConfig, newConfig, logger)
}
