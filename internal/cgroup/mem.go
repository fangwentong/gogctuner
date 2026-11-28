package cgroup

import (
	"fmt"
	"io/ioutil"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// GetMemoryLimit returns cgroup memory limit
func GetMemoryLimit() int64 {
	// Try determining the amount of memory inside docker container.
	// See https://stackoverflow.com/questions/42187085/check-mem-limit-within-a-docker-container
	//
	// Read memory limit according to https://unix.stackexchange.com/questions/242718/how-to-find-out-how-much-memory-lxc-container-is-allowed-to-consume
	// This should properly determine the limit inside lxc container.
	// See https://github.com/VictoriaMetrics/VictoriaMetrics/issues/84
	n, err := getMemStat("memory.limit_in_bytes")
	if err == nil {
		return n
	}
	n, err = getMemoryLimitV2("/proc/self/cgroup", "/proc/self/mountinfo", "/sys/fs/cgroup")
	if err != nil {
		return 0
	}
	return n
}

func GetMemoryUsage() int64 {
	n, err := getMemStat("memory.usage_in_bytes")
	if err == nil {
		return n
	}
	n, err = getMemStatV2("memory.current")
	if err != nil {
		return 0
	}
	return n
}

// see https://www.kernel.org/doc/Documentation/cgroup-v2.txt
func getMemStatV2(statName string) (int64, error) {
	// See https://www.kernel.org/doc/html/latest/admin-guide/cgroup-v2.html#memory-interface-files
	return getStatGeneric(statName, "/sys/fs/cgroup", "/proc/self/cgroup", "0::")
}

// getMemoryLimitV2 resolves the effective cgroup v2 memory.max limit by walking
// the process's cgroup ancestor chain up to the cgroup2 mount root and returning
// the minimum finite limit found.
func getMemoryLimitV2(procCgroupPath, procMountinfoPath, fallbackRoot string) (int64, error) {
	cgSubPath, err := parseCgroupV2Path(procCgroupPath)
	if err != nil {
		return readMemoryMaxFile(filepath.Join(fallbackRoot, "memory.max"))
	}

	mountRoot, mountPoint, ok := findCgroupV2Mount(procMountinfoPath)
	if !ok {
		mountRoot = "/"
		mountPoint = fallbackRoot
	}

	relPath := stripMountRootPrefix(cgSubPath, mountRoot)
	var minLimit int64
	found := false

	cur := relPath
	for {
		var candidate string
		if cur == "" || cur == "/" || cur == "." {
			candidate = filepath.Join(mountPoint, "memory.max")
		} else {
			candidate = filepath.Join(mountPoint, filepath.FromSlash(strings.TrimPrefix(cur, "/")), "memory.max")
		}
		if n, err := readMemoryMaxFile(candidate); err == nil && n > 0 {
			if !found || n < minLimit {
				minLimit = n
				found = true
			}
		}
		if cur == "" || cur == "/" || cur == "." {
			break
		}
		parent := path.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}

	if !found {
		return 0, fmt.Errorf("no finite cgroup v2 memory.max found under %q", mountPoint)
	}
	return minLimit, nil
}

func parseCgroupV2Path(procCgroupPath string) (string, error) {
	data, err := ioutil.ReadFile(procCgroupPath)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "0::") {
			return strings.TrimSpace(strings.TrimPrefix(line, "0::")), nil
		}
	}
	return "", fmt.Errorf("no cgroup v2 entry in %q", procCgroupPath)
}

func findCgroupV2Mount(procMountinfoPath string) (mountRoot, mountPoint string, ok bool) {
	data, err := ioutil.ReadFile(procMountinfoPath)
	if err != nil {
		return "", "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		sepIdx := strings.Index(line, " - ")
		if sepIdx < 0 {
			continue
		}
		left := strings.Fields(line[:sepIdx])
		right := strings.Fields(line[sepIdx+3:])
		if len(left) < 5 || len(right) < 1 {
			continue
		}
		if right[0] != "cgroup2" {
			continue
		}
		return unescapeMountinfoPath(left[3]), unescapeMountinfoPath(left[4]), true
	}
	return "", "", false
}

func stripMountRootPrefix(cgSubPath, mountRoot string) string {
	cgSubPath = path.Clean("/" + strings.TrimPrefix(cgSubPath, "/"))
	mountRoot = path.Clean("/" + strings.TrimPrefix(mountRoot, "/"))
	if mountRoot == "/" {
		return cgSubPath
	}
	if cgSubPath == mountRoot {
		return "/"
	}
	prefix := mountRoot + "/"
	if strings.HasPrefix(cgSubPath, prefix) {
		return "/" + strings.TrimPrefix(cgSubPath, prefix)
	}
	return cgSubPath
}

func unescapeMountinfoPath(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) &&
			s[i+1] >= '0' && s[i+1] <= '7' &&
			s[i+2] >= '0' && s[i+2] <= '7' &&
			s[i+3] >= '0' && s[i+3] <= '7' {
			v, err := strconv.ParseUint(s[i+1:i+4], 8, 8)
			if err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func readMemoryMaxFile(filePath string) (int64, error) {
	data, err := ioutil.ReadFile(filePath)
	if err != nil {
		return 0, err
	}
	s := strings.TrimSpace(string(data))
	if s == "" || s == "max" {
		return 0, fmt.Errorf("unlimited memory.max (%q)", s)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, err
	}
	return n, nil
}

func getMemStat(statName string) (int64, error) {
	return getStatGeneric(statName, "/sys/fs/cgroup/memory", "/proc/self/cgroup", "memory")
}

// GetHierarchicalMemoryLimit returns hierarchical memory limit
// https://www.kernel.org/doc/Documentation/cgroup-v1/memory.txt
func GetHierarchicalMemoryLimit() int64 {
	// See https://github.com/VictoriaMetrics/VictoriaMetrics/issues/699
	n, err := getHierarchicalMemoryLimit("/sys/fs/cgroup/memory", "/proc/self/cgroup")
	if err != nil {
		return 0
	}
	return n
}

func getHierarchicalMemoryLimit(sysfsPrefix, cgroupPath string) (int64, error) {
	data, err := getFileContents("memory.stat", sysfsPrefix, cgroupPath, "memory")
	if err != nil {
		return 0, err
	}
	memStat, err := grepFirstMatch(data, "hierarchical_memory_limit", 1, " ")
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(memStat, 10, 64)
}
