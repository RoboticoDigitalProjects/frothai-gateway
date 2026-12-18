package main

import (
	"fmt"
	"time"
)

func (b *Bundle) prepare() {
	b.indexOnce.Do(func() {
		b.resourceIndex = map[string]Obj{}
		b.scopeIndex = map[string][]Obj{}
		b.routeIndex = map[string][]Obj{}
		b.tokenIndex = map[string]Obj{}
		for _, v := range b.Resources {
			scope := str(v["workspace"]) + "\x00" + str(v["kind"])
			m := obj(v["data"])
			b.resourceIndex[scope+"\x00"+str(m["id"])] = m
			b.scopeIndex[scope] = append(b.scopeIndex[scope], m)
			if str(v["kind"]) == "routes" && flag(m["enabled"]) {
				key := str(m["host"]) + "\x00" + str(m["method"])
				b.routeIndex[key] = append(b.routeIndex[key], Obj{"workspace": v["workspace"], "data": m})
			}
		}
		for _, t := range b.Tokens {
			b.tokenIndex[str(t["digest"])] = t
		}
	})
}
func (b *Bundle) records(ws, kind string) []Obj {
	b.prepare()
	out := []Obj{}
	for _, m := range b.scopeIndex[ws+"\x00"+kind] {
		out = append(out, clone(m))
	}
	return out
}
func (b *Bundle) record(ws, kind, id string) Obj {
	b.prepare()
	if m := b.resourceIndex[ws+"\x00"+kind+"\x00"+id]; m != nil {
		return clone(m)
	}
	return Obj{}
}
func validateBundle(b *Bundle) error {
	if b.Schema != 1 || b.Expires <= seconds() || b.Issued <= 0 || b.Issued > seconds()+30 || b.Expires <= b.Issued || b.Expires-b.Issued > 900 {
		return fmt.Errorf("invalid snapshot schema or lease")
	}
	if b.Revision != bundleChecksum(b) {
		return fmt.Errorf("snapshot checksum mismatch")
	}
	return nil
}
func (a *App) policyVersions(ws string, ids []string) []Obj {
	out := make([]Obj, 0, len(ids))
	for _, id := range ids {
		out = append(out, a.record(ws, "guardrails", id))
	}
	return out
}

const maxCacheBytes = 32 * 1024 * 1024

func (a *App) cacheGet(ws, id string) Obj {
	if a.worker == nil {
		return a.first("SELECT data FROM cache WHERE id=$1 AND workspace=$2 AND expires>$3", id, ws, seconds())
	}
	w := a.worker
	w.mu.Lock()
	defer w.mu.Unlock()
	key := ws + ":" + id
	c, exists := w.cache[key]
	if exists && c.Expires > seconds() {
		return Obj{"data": c.Data}
	}
	if exists {
		delete(w.cache, key)
		w.cacheBytes -= len(c.Data)
	}
	return Obj{}
}
func (a *App) cachePut(ws, id string, ttl int, data Obj) {
	serialized := jsonstr(data)
	if a.worker == nil {
		a.exec("INSERT INTO cache VALUES($1,$2,$3,$4) ON CONFLICT(id) DO UPDATE SET expires=EXCLUDED.expires,data=EXCLUDED.data", id, ws, seconds()+int64(ttl), serialized)
		return
	}
	if len(serialized) > maxCacheBytes {
		return
	}
	w := a.worker
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cache == nil {
		w.cache = map[string]cacheEntry{}
	}
	key := ws + ":" + id
	if old, ok := w.cache[key]; ok {
		w.cacheBytes -= len(old.Data)
		delete(w.cache, key)
	}
	for k, v := range w.cache {
		if v.Expires <= seconds() {
			delete(w.cache, k)
			w.cacheBytes -= len(v.Data)
		}
	}
	for len(w.cache) >= 1000 || w.cacheBytes+len(serialized) > maxCacheBytes {
		oldest := ""
		expires := int64(^uint64(0) >> 1)
		for k, v := range w.cache {
			if v.Expires < expires {
				oldest = k
				expires = v.Expires
			}
		}
		if oldest == "" {
			break
		}
		w.cacheBytes -= len(w.cache[oldest].Data)
		delete(w.cache, oldest)
	}
	w.cache[key] = cacheEntry{Expires: time.Now().Unix() + int64(ttl), Data: serialized}
	w.cacheBytes += len(serialized)
}
