// Package jsonfile — чтение и атомарная запись JSON-файлов состояния
// (настройки, медиатека, сессия). Запись идёт во временный файл в том же
// каталоге с последующим rename: обрыв питания не оставит половину файла.
package jsonfile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// ErrNoFile возвращается, когда файла ещё нет.
var ErrNoFile = errors.New("файл не существует")

// Read читает файл в v.
func Read(path string, v any) error {
	data, err := os.ReadFile(path) //nolint:gosec // путь строит приложение
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNoFile
		}
		return err
	}
	return json.Unmarshal(data, v)
}

// Marshal готовит JSON с отступами — в том виде, в каком он лежит в файле.
func Marshal(v any) ([]byte, error) { return json.MarshalIndent(v, "", "  ") }

// Write сохраняет v в path с правами perm.
func Write(path string, v any, perm os.FileMode) error {
	data, err := Marshal(v)
	if err != nil {
		return err
	}
	return WriteBytes(path, data, perm)
}

// WriteBytes атомарно записывает готовый JSON: данные уже сериализованы, и
// запись можно отдать другому потоку, не копируя состояние под замком.
func WriteBytes(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // после успешного rename это no-op

	if _, err := tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), perm)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	return err
}
