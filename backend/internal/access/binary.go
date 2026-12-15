package access

import (
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
)

// ArborBinaryPath resolves the Arbor CLI that accompanies the running server.
// ARBOR_BINARY can override it; otherwise the sibling binary is preferred over
// a PATH lookup.
func ArborBinaryPath() string {
	if value := strings.TrimSpace(os.Getenv("ARBOR_BINARY")); value != "" {
		return value
	}
	if executable, err := os.Executable(); err == nil {
		dir := filepath.Dir(executable)
		candidates := []string{filepath.Join(dir, "arbor")}
		if goruntime.GOOS == "windows" {
			candidates = append(candidates, filepath.Join(dir, "arbor.exe"))
		}
		for _, candidate := range candidates {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	if path, err := exec.LookPath("arbor"); err == nil {
		return path
	}
	return "arbor"
}
