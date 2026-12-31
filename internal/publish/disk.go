package publish

import (
	"fmt"
	"path/filepath"
	"syscall"
)

// DiskWarnPct 磁盘水位告警阈值（T028：发布明示告警，不静默失败）。
const DiskWarnPct = 90.0

// DiskUsagePct 返回 dir 所在文件系统使用率（0–100）；目录未创建时向上取最近存在的祖先；不可测返回 -1。
func DiskUsagePct(dir string) float64 {
	if dir == "" {
		dir = "."
	}
	dir = filepath.Clean(dir)
	for {
		var st syscall.Statfs_t
		if err := syscall.Statfs(dir, &st); err == nil && st.Blocks > 0 {
			return float64(st.Blocks-st.Bfree) / float64(st.Blocks) * 100
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return -1
		}
		dir = parent
	}
}

// diskWarning 按水位生成告警文案（低于阈值或不可测返回空）。
func diskWarning(pct, threshold float64) string {
	if pct < 0 || pct < threshold {
		return ""
	}
	return fmt.Sprintf("磁盘使用率已达 %.1f%%（告警阈值 %.0f%%），请尽快清理旧版本或扩容", pct, threshold)
}
