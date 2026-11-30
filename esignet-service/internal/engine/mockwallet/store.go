/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package mockwallet

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/thunder-id/thunderid/pkg/thunderidengine/providers"
)

// storeGrace keeps a request readable for a while after it expires so the page and the
// executor can still report EXPIRED instead of "not found".
const storeGrace = 10 * time.Minute

// Store persists mock requests in the engine's runtime store so the executors (reached
// through the flow API) and the mock wallet page / user-code endpoint (reached from a phone)
// share one record, also across replicas when the store is Redis.
type Store struct {
	rs providers.RuntimeStoreProvider
}

// NewStore wraps a runtime store provider.
func NewStore(rs providers.RuntimeStoreProvider) *Store {
	return &Store{rs: rs}
}

// Save writes the request (and its response-code index), with a TTL that outlives its expiry
// by storeGrace.
func (s *Store) Save(ctx context.Context, req *Request) error {
	data, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("mockwallet: marshal request: %w", err)
	}
	ttl := time.Until(time.UnixMilli(req.ExpiresAt)) + storeGrace
	if ttl < time.Minute {
		ttl = time.Minute
	}
	ttlSecs := int64(ttl / time.Second)
	if err := s.rs.Put(ctx, storeNamespace, req.ID, data, ttlSecs); err != nil {
		return fmt.Errorf("mockwallet: store request: %w", err)
	}
	if req.ResponseCode != "" {
		if err := s.rs.Put(ctx, storeNamespace, responseCodeKeyPrefix+req.ResponseCode, []byte(req.ID), ttlSecs); err != nil {
			return fmt.Errorf("mockwallet: index request: %w", err)
		}
	}
	return nil
}

// Get returns the request with the given id, or (nil, nil) when it is unknown or expired
// beyond the grace period.
func (s *Store) Get(ctx context.Context, id string) (*Request, error) {
	if id == "" {
		return nil, nil
	}
	data, err := s.rs.Get(ctx, storeNamespace, id)
	if err != nil {
		return nil, fmt.Errorf("mockwallet: load request: %w", err)
	}
	if len(data) == 0 {
		return nil, nil
	}
	var req Request
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, fmt.Errorf("mockwallet: decode request: %w", err)
	}
	return &req, nil
}

// GetByResponseCode returns the request a response code belongs to, or (nil, nil).
func (s *Store) GetByResponseCode(ctx context.Context, responseCode string) (*Request, error) {
	if responseCode == "" {
		return nil, nil
	}
	id, err := s.rs.Get(ctx, storeNamespace, responseCodeKeyPrefix+responseCode)
	if err != nil {
		return nil, fmt.Errorf("mockwallet: resolve response code: %w", err)
	}
	if len(id) == 0 {
		return nil, nil
	}
	return s.Get(ctx, string(id))
}

// Delete removes the request and its response-code index; unknown ids are not an error.
func (s *Store) Delete(ctx context.Context, req *Request) error {
	if req == nil {
		return nil
	}
	if err := s.rs.Delete(ctx, storeNamespace, req.ID); err != nil {
		return fmt.Errorf("mockwallet: delete request: %w", err)
	}
	if req.ResponseCode != "" {
		if err := s.rs.Delete(ctx, storeNamespace, responseCodeKeyPrefix+req.ResponseCode); err != nil {
			return fmt.Errorf("mockwallet: delete request index: %w", err)
		}
	}
	return nil
}
