package backup

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

const defaultMountInfoPath = "/proc/self/mountinfo"

// MountChecker verifies whether a path is an active mount point.
type MountChecker interface {
	IsMounted(ctx context.Context, path string) (bool, error)
}

type procMountChecker struct {
	mountInfoPath string
}

// NewProcMountChecker returns a MountChecker that triggers automounts via
// os.ReadDir and checks Linux mountinfo for an active mount at path.
func NewProcMountChecker(mountInfoPath string) MountChecker {
	if mountInfoPath == "" {
		mountInfoPath = defaultMountInfoPath
	}
	return procMountChecker{mountInfoPath: mountInfoPath}
}

func (c procMountChecker) IsMounted(_ context.Context, path string) (bool, error) {
	clean := filepath.Clean(path)
	if _, err := os.ReadDir(clean); err != nil {
		slog.Debug("automount trigger read failed", "path", clean, "error", err)
	}
	raw, err := os.ReadFile(c.mountInfoPath)
	if err != nil {
		return false, err
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 && unescapeMountPath(fields[4]) == clean {
			return true, nil
		}
	}
	return false, nil
}

func unescapeMountPath(s string) string {
	return strings.NewReplacer(
		`\040`, " ",
		`\011`, "\t",
		`\012`, "\n",
		`\134`, `\`,
	).Replace(s)
}
