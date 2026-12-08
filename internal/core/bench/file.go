package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// ResultFile — имя файла результатов бенча в корне каталога бенча.
const ResultFile = "bench.json"

// ReadResult читает и разбирает bench.json по пути path.
func ReadResult(path string) (*Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("чтение результата %s: %w", path, err)
	}
	var res Result
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, fmt.Errorf("разбор результата %s: %w", path, err)
	}
	return &res, nil
}

// WriteResult атомарно перезаписывает bench.json: временный файл в том же
// каталоге, затем os.Rename. Права 0644 (в файле нет вывода агентов).
func WriteResult(path string, res *Result) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("создание каталога %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return fmt.Errorf("сборка результата бенча: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".bench-*.json")
	if err != nil {
		return fmt.Errorf("создание временного файла в %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("запись временного файла %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("закрытие временного файла %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("права временного файла %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("перемещение результата в %s: %w", path, err)
	}
	return nil
}
