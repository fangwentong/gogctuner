package cgroup

import (
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGetHierarchicalMemoryLimitSuccess(t *testing.T) {
	f := func(sysPath, cgroupPath string, want int64) {
		t.Helper()
		got, err := getHierarchicalMemoryLimit(sysPath, cgroupPath)
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		if got != want {
			t.Fatalf("unexpected result, got: %d, want %d", got, want)
		}
	}
	f("testdata/", "testdata/self/cgroup", 16)
	f("testdata/cgroup", "testdata/self/cgroup", 120)
}

func TestGetHierarchicalMemoryLimitFailure(t *testing.T) {
	f := func(sysPath, cgroupPath string) {
		t.Helper()
		got, err := getHierarchicalMemoryLimit(sysPath, cgroupPath)
		if err == nil {
			t.Fatalf("expecting non-nil error")
		}
		if got != 0 {
			t.Fatalf("unexpected result, got: %d, want 0", got)
		}
	}
	f("testdata/", "testdata/none_existing_folder")
}

func makeTempDir(t *testing.T) (string, func()) {
	t.Helper()
	dir, err := ioutil.TempDir("", "gogctuner-cgroup-*")
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	return dir, func() { _ = os.RemoveAll(dir) }
}

func writeFixtureFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := ioutil.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func TestGetMemoryLimitV2AncestorChain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cgroup v2 POSIX mountinfo path fixtures are not applicable on Windows")
	}

	t.Run("isolated namespace 0::/", func(t *testing.T) {
		root, cleanup := makeTempDir(t)
		defer cleanup()
		cgRoot := filepath.Join(root, "sys", "fs", "cgroup")
		writeFixtureFile(t, filepath.Join(cgRoot, "memory.max"), "1073741824\n")
		procCg := filepath.Join(root, "proc_cgroup")
		procMount := filepath.Join(root, "proc_mountinfo")
		writeFixtureFile(t, procCg, "0::/\n")
		writeFixtureFile(t, procMount, fmt.Sprintf("29 22 0:26 / %s rw,nosuid - cgroup2 cgroup2 rw\n", cgRoot))

		got, err := getMemoryLimitV2(procCg, procMount, "/nonexistent")
		if err != nil || got != 1073741824 {
			t.Fatalf("expected 1073741824, got %d (err=%v)", got, err)
		}
	})

	t.Run("nested child limit with root max", func(t *testing.T) {
		root, cleanup := makeTempDir(t)
		defer cleanup()
		cgRoot := filepath.Join(root, "cgroup2")
		writeFixtureFile(t, filepath.Join(cgRoot, "memory.max"), "max\n")
		writeFixtureFile(t, filepath.Join(cgRoot, "kubepods.slice", "memory.max"), "max\n")
		writeFixtureFile(t, filepath.Join(cgRoot, "kubepods.slice", "pod1", "memory.max"), "536870912\n")
		procCg := filepath.Join(root, "proc_cgroup")
		procMount := filepath.Join(root, "proc_mountinfo")
		writeFixtureFile(t, procCg, "0::/kubepods.slice/pod1\n")
		writeFixtureFile(t, procMount, fmt.Sprintf("29 22 0:26 / %s rw - cgroup2 cgroup2 rw\n", cgRoot))

		got, err := getMemoryLimitV2(procCg, procMount, "/nonexistent")
		if err != nil || got != 536870912 {
			t.Fatalf("expected 536870912, got %d (err=%v)", got, err)
		}
	})

	t.Run("parent limit smaller than child", func(t *testing.T) {
		root, cleanup := makeTempDir(t)
		defer cleanup()
		cgRoot := filepath.Join(root, "cgroup2")
		writeFixtureFile(t, filepath.Join(cgRoot, "memory.max"), "max\n")
		writeFixtureFile(t, filepath.Join(cgRoot, "kubepods.slice", "memory.max"), "268435456\n")
		writeFixtureFile(t, filepath.Join(cgRoot, "kubepods.slice", "pod1", "memory.max"), "536870912\n")
		procCg := filepath.Join(root, "proc_cgroup")
		procMount := filepath.Join(root, "proc_mountinfo")
		writeFixtureFile(t, procCg, "0::/kubepods.slice/pod1\n")
		writeFixtureFile(t, procMount, fmt.Sprintf("29 22 0:26 / %s rw - cgroup2 cgroup2 rw\n", cgRoot))

		got, err := getMemoryLimitV2(procCg, procMount, "/nonexistent")
		if err != nil || got != 268435456 {
			t.Fatalf("expected parent min 268435456, got %d (err=%v)", got, err)
		}
	})

	t.Run("all max falls back with error", func(t *testing.T) {
		root, cleanup := makeTempDir(t)
		defer cleanup()
		cgRoot := filepath.Join(root, "cgroup2")
		writeFixtureFile(t, filepath.Join(cgRoot, "memory.max"), "max\n")
		writeFixtureFile(t, filepath.Join(cgRoot, "kubepods.slice", "memory.max"), "max\n")
		procCg := filepath.Join(root, "proc_cgroup")
		procMount := filepath.Join(root, "proc_mountinfo")
		writeFixtureFile(t, procCg, "0::/kubepods.slice\n")
		writeFixtureFile(t, procMount, fmt.Sprintf("29 22 0:26 / %s rw - cgroup2 cgroup2 rw\n", cgRoot))

		got, err := getMemoryLimitV2(procCg, procMount, "/nonexistent")
		if err == nil || got != 0 {
			t.Fatalf("expected error and 0 when all levels are max, got %d (err=%v)", got, err)
		}
	})

	t.Run("non-root mountinfo root prefix and octal space escape", func(t *testing.T) {
		root, cleanup := makeTempDir(t)
		defer cleanup()
		cgRoot := filepath.Join(root, "cg mount")
		writeFixtureFile(t, filepath.Join(cgRoot, "memory.max"), "max\n")
		writeFixtureFile(t, filepath.Join(cgRoot, "app", "memory.max"), "134217728\n")
		procCg := filepath.Join(root, "proc_cgroup")
		procMount := filepath.Join(root, "proc_mountinfo")
		writeFixtureFile(t, procCg, "0::/lxc/container1/app\n")
		escapedMount := filepath.Join(root, `cg\040mount`)
		writeFixtureFile(t, procMount, fmt.Sprintf("29 22 0:26 /lxc/container1 %s rw - cgroup2 cgroup2 rw\n", escapedMount))

		got, err := getMemoryLimitV2(procCg, procMount, "/nonexistent")
		if err != nil || got != 134217728 {
			t.Fatalf("expected 134217728, got %d (err=%v)", got, err)
		}
	})
}

func TestGetMemoryUsageV2NestedCgroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cgroup v2 POSIX mountinfo path fixtures are not applicable on Windows")
	}
	root, cleanup := makeTempDir(t)
	defer cleanup()
	cgRoot := filepath.Join(root, "cgroup2")
	// Root has host-wide usage, nested pod has actual container usage; must read nested pod, NOT root!
	writeFixtureFile(t, filepath.Join(cgRoot, "memory.current"), "9999999999\n")
	writeFixtureFile(t, filepath.Join(cgRoot, "kubepods.slice", "pod1", "memory.current"), "67108864\n")
	procCg := filepath.Join(root, "proc_cgroup")
	procMount := filepath.Join(root, "proc_mountinfo")
	writeFixtureFile(t, procCg, "0::/kubepods.slice/pod1\n")
	writeFixtureFile(t, procMount, fmt.Sprintf("29 22 0:26 / %s rw - cgroup2 cgroup2 rw\n", cgRoot))

	got, err := getMemoryUsageV2(procCg, procMount, "/nonexistent")
	if err != nil || got != 67108864 {
		t.Fatalf("expected nested pod memory.current 67108864, got %d (err=%v)", got, err)
	}
}
