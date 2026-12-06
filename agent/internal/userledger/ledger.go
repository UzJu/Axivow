// Package userledger records the machine service's per-user integration state.
//
// The ledger is a machine-level file (0600) under the Agent state directory. It
// backs the all-users repair cadence, the interim multi-home capability merge,
// and diagnostics. It never stores event content, prompts or credentials.
package userledger

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const ledgerFileName = "user-integrations.json"

// Ledger is the on-disk snapshot.
type Ledger struct {
	Version   int              `json:"version"`
	LastRunAt time.Time        `json:"last_run_at"`
	Users     map[string]*User `json:"users"`
}

// User records one home's integration state. The map key is the cleaned home
// path; Home repeats it for readability.
type User struct {
	Home            string              `json:"home"`
	Products        map[string]*Product `json:"products,omitempty"`
	HelperInstalled bool                `json:"helper_installed"`
	LastError       string              `json:"last_error,omitempty"`
	LastRepairAt    time.Time           `json:"last_repair_at,omitempty"`
	// GapAt throttles repeated AxivowCoverageGap reports by reason.
	GapAt map[string]time.Time `json:"gap_at,omitempty"`
}

// Product records one adapter's state for one home.
type Product struct {
	Detected      bool      `json:"detected"`
	Installed     bool      `json:"installed"`
	LastError     string    `json:"last_error,omitempty"`
	LastInstallAt time.Time `json:"last_install_at,omitempty"`
}

// Path returns the ledger path for a machine state directory.
func Path(machineStateDir string) string {
	return filepath.Join(machineStateDir, ledgerFileName)
}

// Load reads the ledger. A missing file is an empty ledger, not an error.
func Load(path string) (*Ledger, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty(), nil
	}
	if err != nil {
		return nil, err
	}
	var l Ledger
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, err
	}
	if l.Users == nil {
		l.Users = map[string]*User{}
	}
	return &l, nil
}

func empty() *Ledger {
	return &Ledger{Version: 1, Users: map[string]*User{}}
}

// Save writes the ledger atomically with 0600 permissions.
func Save(path string, l *Ledger) error {
	if l == nil {
		l = empty()
	}
	if l.Users == nil {
		l.Users = map[string]*User{}
	}
	l.Version = 1
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".user-integrations-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Due reports whether the repair pass is due at now.
func Due(l *Ledger, interval time.Duration, now time.Time) bool {
	if l == nil || l.LastRunAt.IsZero() {
		return true
	}
	return !now.Before(l.LastRunAt.Add(interval))
}

// UserFor returns (creating when missing) the record for one home.
func (l *Ledger) UserFor(home string) *User {
	if l.Users == nil {
		l.Users = map[string]*User{}
	}
	u := l.Users[home]
	if u == nil {
		u = &User{Home: home, Products: map[string]*Product{}, GapAt: map[string]time.Time{}}
		l.Users[home] = u
	}
	if u.Products == nil {
		u.Products = map[string]*Product{}
	}
	if u.GapAt == nil {
		u.GapAt = map[string]time.Time{}
	}
	return u
}

// ProductFor returns (creating when missing) the product record.
func (u *User) ProductFor(id string) *Product {
	if u.Products == nil {
		u.Products = map[string]*Product{}
	}
	p := u.Products[id]
	if p == nil {
		p = &Product{}
		u.Products[id] = p
	}
	return p
}

// ShouldReportGap reports whether reason has not been reported for this home
// within throttle. It records now when it returns true.
func (u *User) ShouldReportGap(reason string, throttle time.Duration, now time.Time) bool {
	if u.GapAt == nil {
		u.GapAt = map[string]time.Time{}
	}
	if last, ok := u.GapAt[reason]; ok && now.Sub(last) < throttle {
		return false
	}
	u.GapAt[reason] = now
	return true
}
