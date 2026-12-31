// Package state remembers the last result of each project.
package state

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/fsx"
	"leblanc.io/ravigote/internal/i18n"
)

// Status is the outcome of a project.
type Status string

// Possible outcomes.
const (
	UpToDate     Status = "up_to_date"
	BranchPushed Status = "branch_pushed"
	MROpened     Status = "mr_opened"
	Merged       Status = "merged"
	NoScript     Status = "no_script"
	ScriptFailed Status = "script_failed"
	TestsFailed  Status = "tests_failed"
	CINotGreen   Status = "ci_not_green"
	Failed       Status = "error"
)

var labels = map[Status]string{
	UpToDate:     "status.up_to_date",
	BranchPushed: "status.branch_pushed",
	MROpened:     "status.mr_opened",
	Merged:       "status.merged",
	NoScript:     "status.no_script",
	ScriptFailed: "status.script_failed",
	TestsFailed:  "status.tests_failed",
	CINotGreen:   "status.ci_not_green",
	Failed:       "status.error",
}

// Label returns the translated status.
func (s Status) Label() string { return i18n.T(labels[s]) }

// Entry is the last result of a project.
type Entry struct {
	Status Status    `json:"status"`
	Detail string    `json:"detail,omitempty"`
	URL    string    `json:"url,omitempty"`
	Date   time.Time `json:"date"`
}

// Summary returns the translated status followed by its date.
func (e Entry) Summary() string {
	return i18n.T("format.result", e.Status.Label(), e.Date.Local().Format(i18n.T("format.datetime")))
}

// Load reads all the entries.
func Load(paths config.Paths) (map[string]Entry, error) {
	entries := map[string]Entry{}
	data, err := os.ReadFile(paths.State())
	if errors.Is(err, fs.ErrNotExist) {
		return entries, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, i18n.E("state.invalid", paths.State(), err)
	}
	return entries, nil
}

// Update changes the entries under a lock.
func Update(paths config.Paths, change func(map[string]Entry)) error {
	unlock, err := fsx.Lock(paths.Lock(".state"))
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := Load(paths)
	if err != nil {
		return err
	}
	change(entries)
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteFile(paths.State(), append(data, '\n'))
}
