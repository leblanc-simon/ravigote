// Package runlog creates the log file of a project run.
package runlog

import (
	"os"
	"path/filepath"
	"time"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/secrets"
)

// Log is a private log file without secrets.
type Log struct {
	*secrets.Writer
	Path string
	file *os.File
}

// Create opens a new log for the project.
func Create(paths config.Paths, name string, redactor *secrets.Redactor) (*Log, error) {
	if err := os.MkdirAll(paths.Logs(), 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(paths.Logs(), name+"-"+time.Now().Format("20060102-150405.000")+".log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return &Log{Writer: redactor.Writer(file), Path: path, file: file}, nil
}

// Close writes what is left and closes the file.
func (l *Log) Close() {
	_ = l.Flush()
	_ = l.file.Close()
}
