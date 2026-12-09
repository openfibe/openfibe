package run

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Замороженный тест change'а own-git-config: git самого fibe запускается только через
// gitx.Run (design §1). Исключение — git инструмента terminal: это команда модели.
func TestOwnGitGoesThroughRun(t *testing.T) {
	direct := regexp.MustCompile(`(proc\.Run|exec\.Command(Context)?)\([^\n]*"git"`)
	found := 0
	for _, root := range []string{filepath.Join("..", "..", "..", "internal"), filepath.Join("..", "..", "..", "cmd")} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, line := range direct.FindAllString(string(data), -1) {
				found++
				if filepath.Base(path) != "gitx.go" {
					t.Errorf("%s: git мимо gitx.Run: %s", path, line)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if found != 1 {
		t.Errorf("прямых запусков git %d, ожидали один — внутри gitx.Run", found)
	}
}
