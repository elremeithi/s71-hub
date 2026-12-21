// Package db is a thin JSON-over-bbolt key/value store.
package db

import (
	"encoding/json"
	"time"

	bolt "go.etcd.io/bbolt"
)

type DB struct{ b *bolt.DB }

func Open(path string) (*DB, error) {
	b, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 5 * time.Second})
	if err != nil {
		return nil, err
	}
	return &DB{b}, nil
}

func (d *DB) Close() error { return d.b.Close() }

func (d *DB) Put(bucket, key string, v any) error {
	js, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return d.b.Update(func(tx *bolt.Tx) error {
		bk, err := tx.CreateBucketIfNotExists([]byte(bucket))
		if err != nil {
			return err
		}
		return bk.Put([]byte(key), js)
	})
}

// Batch writes many values in one transaction. nil values delete.
func (d *DB) Batch(bucket string, kv map[string]any) error {
	return d.b.Update(func(tx *bolt.Tx) error {
		bk, err := tx.CreateBucketIfNotExists([]byte(bucket))
		if err != nil {
			return err
		}
		for k, v := range kv {
			if v == nil {
				if err := bk.Delete([]byte(k)); err != nil {
					return err
				}
				continue
			}
			js, err := json.Marshal(v)
			if err != nil {
				return err
			}
			if err := bk.Put([]byte(k), js); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) Get(bucket, key string, v any) (bool, error) {
	var found bool
	err := d.b.View(func(tx *bolt.Tx) error {
		bk := tx.Bucket([]byte(bucket))
		if bk == nil {
			return nil
		}
		js := bk.Get([]byte(key))
		if js == nil {
			return nil
		}
		found = true
		return json.Unmarshal(js, v)
	})
	return found, err
}

func (d *DB) Delete(bucket, key string) error {
	return d.b.Update(func(tx *bolt.Tx) error {
		bk := tx.Bucket([]byte(bucket))
		if bk == nil {
			return nil
		}
		return bk.Delete([]byte(key))
	})
}

func (d *DB) DropBucket(bucket string) error {
	return d.b.Update(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte(bucket)) == nil {
			return nil
		}
		return tx.DeleteBucket([]byte(bucket))
	})
}

// ForEach iterates raw JSON values.
func (d *DB) ForEach(bucket string, fn func(key string, js []byte) error) error {
	return d.b.View(func(tx *bolt.Tx) error {
		bk := tx.Bucket([]byte(bucket))
		if bk == nil {
			return nil
		}
		return bk.ForEach(func(k, v []byte) error { return fn(string(k), v) })
	})
}
