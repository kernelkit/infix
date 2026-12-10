// SPDX-License-Identifier: MIT

package testutil

import (
	"context"
	"encoding/json"
	"sync"

	"infix/webui/internal/restconf"
)

type mockEntry struct {
	body any
	err  error
}

type MockFetcher struct {
	mu        sync.Mutex
	responses map[string]mockEntry
	errors    map[string]error
	// Patches records every YangPatch sent, for tests to assert on.
	Patches []*restconf.YangPatch
	// Posts records the path of every PostJSON, for tests to assert on.
	Posts []string
	// Datastores holds the raw JSON GetDatastore returns per datastore name.
	Datastores map[string]json.RawMessage
	// CopyError is what CopyDatastore fails with, nil for success.
	CopyError error
	// Copies records every CopyDatastore as "src>dst".
	Copies []string
}

func NewMockFetcher() *MockFetcher {
	return &MockFetcher{
		responses: make(map[string]mockEntry),
		errors:    make(map[string]error),
	}
}

func (m *MockFetcher) SetResponse(path string, body any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.responses[path] = mockEntry{body: body}
}

func (m *MockFetcher) SetError(path string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.errors[path] = err
}

func (m *MockFetcher) GetAll(ctx context.Context, path string, target any) error {
	return m.Get(ctx, path, target)
}

func (m *MockFetcher) Get(_ context.Context, path string, target any) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err, ok := m.errors[path]; ok {
		return err
	}

	entry, ok := m.responses[path]
	if !ok {
		return nil
	}

	raw, err := json.Marshal(entry.body)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

func (m *MockFetcher) GetRaw(_ context.Context, path string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err, ok := m.errors[path]; ok {
		return nil, err
	}

	entry, ok := m.responses[path]
	if !ok {
		return []byte("{}"), nil
	}

	return json.Marshal(entry.body)
}

func (m *MockFetcher) Post(_ context.Context, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err, ok := m.errors[path]; ok {
		return err
	}
	return nil
}

func (m *MockFetcher) PostJSON(_ context.Context, path string, _ any) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.Posts = append(m.Posts, path)
	if err, ok := m.errors[path]; ok {
		return err
	}
	return nil
}

// CallRPC records the path like PostJSON and answers with the response
// set for it, if any.
func (m *MockFetcher) CallRPC(_ context.Context, path string, _ any, output any) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.Posts = append(m.Posts, path)
	if err, ok := m.errors[path]; ok {
		return err
	}
	entry, ok := m.responses[path]
	if !ok || output == nil {
		return nil
	}
	raw, err := json.Marshal(entry.body)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, output)
}

func (m *MockFetcher) GetYANG(_ context.Context, _, _ string) ([]byte, error) { return nil, nil }
func (m *MockFetcher) Put(_ context.Context, _ string, _ any) error           { return nil }
func (m *MockFetcher) Patch(_ context.Context, _ string, _ any) error         { return nil }
func (m *MockFetcher) Delete(_ context.Context, _ string) error               { return nil }

// YangPatch records p and fails with the error registered for its target.
func (m *MockFetcher) YangPatch(_ context.Context, p *restconf.YangPatch) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Patches = append(m.Patches, p)
	if err, ok := m.errors[p.Target]; ok {
		return err
	}
	return nil
}

func (m *MockFetcher) GetDatastore(_ context.Context, datastore string) (json.RawMessage, error) {
	if raw, ok := m.Datastores[datastore]; ok {
		return raw, nil
	}
	return json.RawMessage("{}"), nil
}

func (m *MockFetcher) GetDatastoreExplicit(ctx context.Context, datastore string) (json.RawMessage, error) {
	if err, ok := m.errors["ds:"+datastore]; ok {
		return nil, err
	}
	return m.GetDatastore(ctx, datastore)
}

func (m *MockFetcher) GetDatastoreTrimmed(ctx context.Context, datastore string) (json.RawMessage, error) {
	return m.GetDatastoreExplicit(ctx, datastore)
}

func (m *MockFetcher) PutDatastore(_ context.Context, _ string, _ json.RawMessage) error {
	return nil
}

func (m *MockFetcher) CopyDatastore(_ context.Context, src, dst string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Copies = append(m.Copies, src+">"+dst)
	return m.CopyError
}
