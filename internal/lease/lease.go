package lease

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/store"
)

const filename = ".lease"

type Lease struct {
	Owner     string `json:"owner"`
	ClaimedAt string `json:"claimed_at"`
	Note      string `json:"note"`
}

// The stream lock covers all lease operations, including publication and reads.
func Read(dir string) (*Lease, error) {
	path := filepath.Join(dir, filename)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, apperr.New(apperr.Invalid, "%s must be a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var value Lease
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, apperr.New(apperr.Invalid, "invalid lease in %s: %v", path, err)
	}
	if _, err := time.Parse(time.RFC3339, value.ClaimedAt); err != nil || strings.TrimSpace(value.Owner) == "" {
		return nil, apperr.New(apperr.Invalid, "invalid owner or claimed_at in %s", path)
	}
	return &value, nil
}

func Check(dir, owner string, force bool) error {
	if force {
		return nil
	}
	value, err := Read(dir)
	if err != nil {
		return err
	}
	if value != nil && value.Owner != owner {
		return conflict(dir, value)
	}
	return nil
}

func Claim(dir, owner, note string, force bool) (*Lease, error) {
	if strings.TrimSpace(owner) == "" {
		return nil, apperr.New(apperr.Invalid, "an owner is required. Set default_owner or pass an explicit owner")
	}
	current, err := Read(dir)
	if err != nil && !force {
		return nil, err
	}
	if current != nil && !force {
		if current.Owner == owner {
			return current, nil
		}
		return nil, conflict(dir, current)
	}
	value := &Lease{Owner: owner, Note: note, ClaimedAt: time.Now().UTC().Format(time.RFC3339)}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, filename)
	data = append(data, '\n')
	if force {
		if err := store.Replace(path, data); err != nil {
			return nil, err
		}
		return value, nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil, apperr.New(apperr.Lease, "stream %q is already leased", filepath.Base(dir))
	}
	if err != nil {
		return nil, err
	}
	_, err = file.Write(data)
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, errors.Join(err, os.Remove(path))
	}
	return value, nil
}

func Release(dir, owner string, force bool) error {
	if err := Check(dir, owner, force); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(dir, filename))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func conflict(dir string, value *Lease) *apperr.Error {
	err := apperr.New(apperr.Lease, "stream %q is currently leased by %q", filepath.Base(dir), value.Owner)
	err.Details = map[string]string{"owner": value.Owner, "claimed_at": value.ClaimedAt}
	return err
}
