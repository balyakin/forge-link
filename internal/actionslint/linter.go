package actionslint

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func Lint(root string) (Report, error) {
	var report Report
	dirs := []string{
		filepath.Join(root, ".forgejo", "workflows"),
		filepath.Join(root, ".github", "workflows"),
	}
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d == nil || d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".yml") && !strings.HasSuffix(path, ".yaml") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			report.Workflows = append(report.Workflows, analyzeContent(path, string(raw)))
			return nil
		})
	}
	return report, nil
}
