package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

const maxTelemetryBytes = 16 * 1024 * 1024

func syncDirectory(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func (w *WorkerState) eventPath(row queuedEvent) string {
	return filepath.Join(w.dir, "events", hash(row.Workspace+":"+str(row.Event["id"]))+".enc")
}

// Serialize journal operations separately. No disk I/O holds the serving-state mutex.
func (w *WorkerState) enqueue(ws string, m Obj) bool {
	row := queuedEvent{Workspace: ws, Event: clone(m)}
	raw := []byte(jsonstr(row))
	row.bytes = len(raw)
	if ws == "" || str(m["id"]) == "" || str(m["type"]) != "request" || len(raw) > 64*1024 {
		w.mu.Lock()
		w.dropped++
		w.mu.Unlock()
		return false
	}
	w.spoolMu.Lock()
	defer w.spoolMu.Unlock()
	w.mu.Lock()
	for _, q := range w.queue {
		if q.Workspace == ws && str(q.Event["id"]) == str(m["id"]) {
			w.mu.Unlock()
			return true
		}
	}
	if len(w.queue) >= 2000 || w.queueBytes+len(raw) > maxTelemetryBytes {
		w.dropped++
		w.mu.Unlock()
		log.Print("telemetry journal full; event dropped")
		return false
	}
	w.mu.Unlock()
	sealed, e := seal(w.token, raw)
	if e == nil {
		if w.spoolWrite != nil {
			e = w.spoolWrite(w.eventPath(row), sealed)
		} else {
			e = atomicFile(w.eventPath(row), sealed)
		}
	}
	if e != nil {
		w.mu.Lock()
		w.dropped++
		w.spoolErrors++
		w.mu.Unlock()
		log.Print("telemetry journal write failed")
		return false
	}
	w.mu.Lock()
	w.queue = append(w.queue, row)
	w.queueBytes += len(raw)
	w.mu.Unlock()
	return true
}
func (w *WorkerState) acknowledge(batch []queuedEvent) error {
	if len(batch) == 0 {
		return nil
	}
	w.spoolMu.Lock()
	defer w.spoolMu.Unlock()
	failed := []queuedEvent{}
	removedBytes := 0
	var failure error
	for _, row := range batch {
		e := os.Remove(w.eventPath(row))
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			failed = append(failed, row)
			failure = e
		} else {
			removedBytes += row.bytes
		}
	}
	w.mu.Lock()
	w.queue = append(failed, w.queue[len(batch):]...)
	w.queueBytes -= removedBytes
	if failure != nil {
		w.spoolErrors++
	}
	w.mu.Unlock()
	if e := syncDirectory(filepath.Join(w.dir, "events")); e != nil {
		return e
	}
	return failure
}
func (w *WorkerState) loadTelemetry() error {
	path := filepath.Join(w.dir, "events")
	if e := os.MkdirAll(path, 0700); e != nil {
		return e
	}
	if e := syncDirectory(w.dir); e != nil {
		return e
	}
	entries, e := os.ReadDir(path)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".enc") {
			continue
		}
		file := filepath.Join(path, entry.Name())
		f, e := os.Open(file)
		if e != nil {
			return e
		}
		encrypted, e := io.ReadAll(io.LimitReader(f, 128*1024))
		f.Close()
		if e != nil {
			return e
		}
		plain, e := unseal(w.token, encrypted)
		var row queuedEvent
		if e == nil {
			e = json.Unmarshal(plain, &row)
		}
		if e != nil || len(plain) > 64*1024 || row.Workspace == "" || str(row.Event["id"]) == "" || str(row.Event["type"]) != "request" || filepath.Base(w.eventPath(row)) != entry.Name() {
			if e = os.Rename(file, file+".invalid"); e != nil {
				return e
			}
			w.spoolErrors++
			w.dropped++
			log.Print("invalid telemetry journal entry quarantined")
			continue
		}
		if len(w.queue) >= 2000 || w.queueBytes+len(plain) > maxTelemetryBytes {
			return fmt.Errorf("saved telemetry exceeds journal capacity")
		}
		row.bytes = len(plain)
		w.queue = append(w.queue, row)
		w.queueBytes += len(plain)
	}
	// Migrate the previous encrypted queue once, retaining the old file as a recovery copy.
	legacy := filepath.Join(w.dir, "telemetry.enc")
	if data, e := os.ReadFile(legacy); e == nil {
		plain, e := unseal(w.token, data)
		if e != nil {
			return fmt.Errorf("cannot decrypt legacy telemetry journal")
		}
		var rows []queuedEvent
		if e = json.Unmarshal(plain, &rows); e != nil {
			return e
		}
		for _, row := range rows {
			if !w.enqueue(row.Workspace, row.Event) {
				return fmt.Errorf("legacy telemetry migration incomplete; source preserved")
			}
		}
		if e = os.Rename(legacy, legacy+".migrated"); e != nil {
			return e
		}
		return syncDirectory(w.dir)
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return nil
}
