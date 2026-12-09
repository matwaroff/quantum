// Package store persists the runtime's revisions in recording order.
package store

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"go.etcd.io/bbolt"

	"quantum"
)

const recordsBucket = "revisions-v1"
const lockTimeout = 5 * time.Second

// Record validates and appends a revision inside one write transaction.
func Record(path string, entry quantum.Entry) (quantum.Ref, error) {
	if entry.Git != nil {
		return quantum.Ref{}, errors.New("use quantum git track to record Git evidence")
	}
	var ref quantum.Ref
	err := update(path, func(tx *writeTx) error {
		if previous, _ := tx.runtime.Latest(entry.ID); previous.Git != nil {
			return fmt.Errorf("%q is managed by quantum git refresh", entry.ID)
		}
		var err error
		ref, err = tx.record(entry)
		return err
	})
	if err != nil {
		return quantum.Ref{}, err
	}
	return ref, nil
}

type writeTx struct {
	*bbolt.Tx
	runtime *quantum.Runtime
}

func update(path string, write func(*writeTx) error) error {
	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: lockTimeout})
	if err != nil {
		return fmt.Errorf("open store %q: %w", path, err)
	}
	defer db.Close()
	err = db.Update(func(tx *bbolt.Tx) error {
		runtime, err := replay(tx.Bucket([]byte(recordsBucket)))
		if err != nil {
			return err
		}
		return write(&writeTx{Tx: tx, runtime: runtime})
	})
	if err != nil {
		return fmt.Errorf("update store %q: %w", path, err)
	}
	return nil
}

func (tx *writeTx) record(entry quantum.Entry) (quantum.Ref, error) {
	previous, _ := tx.runtime.Latest(entry.ID)
	ref, err := tx.runtime.Record(entry)
	if err != nil || ref.Revision == previous.Revision {
		return ref, err
	}
	records, err := tx.CreateBucketIfNotExists([]byte(recordsBucket))
	if err != nil {
		return quantum.Ref{}, err
	}
	sequence, err := records.NextSequence()
	if err != nil {
		return quantum.Ref{}, err
	}
	var key [8]byte
	binary.BigEndian.PutUint64(key[:], sequence)
	data, err := json.Marshal(quantum.Knowledge{Entry: entry, Revision: ref.Revision})
	if err != nil {
		return quantum.Ref{}, err
	}
	return ref, records.Put(key[:], data)
}

// Load returns a detached snapshot. A missing or still-empty store has no entries.
func Load(path string) (*quantum.Runtime, error) {
	runtime, _, err := load(path, "")
	return runtime, err
}

// Resolve reads the review queue and Git coverage from the same store snapshot.
func Resolve(path, scope string) (quantum.Resolution, error) {
	runtime, checkpoint, err := load(path, scope)
	if err != nil {
		return quantum.Resolution{}, err
	}
	result := runtime.Resolve(scope)
	result.Unclassified = checkpoint.Unclassified
	return result, nil
}

func load(path, scope string) (*quantum.Runtime, gitCheckpoint, error) {
	var checkpoint gitCheckpoint
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return new(quantum.Runtime), checkpoint, nil
	}
	if err != nil {
		return nil, checkpoint, fmt.Errorf("open store %q: %w", path, err)
	}
	// A writer can create the file before it has initialized the database.
	if info.Mode().IsRegular() && info.Size() == 0 {
		return new(quantum.Runtime), checkpoint, nil
	}
	db, err := bbolt.Open(path, 0o600, &bbolt.Options{
		Timeout: lockTimeout, ReadOnly: true,
		OpenFile: func(name string, flag int, mode os.FileMode) (*os.File, error) {
			return os.OpenFile(name, flag&^os.O_CREATE, mode)
		},
	})
	if err != nil {
		return nil, checkpoint, fmt.Errorf("open store %q: %w", path, err)
	}
	defer db.Close()

	var runtime *quantum.Runtime
	err = db.View(func(tx *bbolt.Tx) error {
		var err error
		runtime, err = replay(tx.Bucket([]byte(recordsBucket)))
		if err != nil || scope == "" {
			return err
		}
		checkpoint, err = readGitCheckpoint(tx, scope)
		return err
	})
	if err != nil {
		return nil, checkpoint, fmt.Errorf("load store %q: %w", path, err)
	}
	return runtime, checkpoint, nil
}

func replay(records *bbolt.Bucket) (*quantum.Runtime, error) {
	runtime := new(quantum.Runtime)
	if records == nil {
		return runtime, nil
	}
	err := records.ForEach(func(key, data []byte) error {
		var saved quantum.Knowledge
		if err := json.Unmarshal(data, &saved); err != nil {
			return fmt.Errorf("decode revision at %x: %w", key, err)
		}
		ref, err := runtime.Record(saved.Entry)
		if err != nil {
			return fmt.Errorf("replay %s revision %d: %w", saved.ID, saved.Revision, err)
		}
		if ref.Revision != saved.Revision {
			return fmt.Errorf("replay %s: expected revision %d, found %d", saved.ID, saved.Revision, ref.Revision)
		}
		return nil
	})
	return runtime, err
}
