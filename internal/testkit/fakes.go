package testkit

import (
	"bytes"
	"context"
	"io"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/ports"
)

// FixedClock returns a deterministic timestamp for tests.
type FixedClock struct {
	mu  sync.RWMutex
	now time.Time
}

func NewFixedClock(t time.Time) *FixedClock {
	return &FixedClock{now: t}
}

func (c *FixedClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *FixedClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type memFile struct {
	data    []byte
	modTime time.Time
}

// InMemoryMindFS implements ports.MindFS completely in memory with identical security guards.
type InMemoryMindFS struct {
	mu    sync.RWMutex
	files map[string]memFile
	dirs  map[string]bool
	clock ports.Clock
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now().UTC() }

// NewInMemoryMindFS returns an in-memory MindFS stamped by the UTC wall clock.
func NewInMemoryMindFS() *InMemoryMindFS {
	return NewInMemoryMindFSWithClock(wallClock{})
}

// NewInMemoryMindFSWithClock returns an in-memory MindFS whose mod times come from clock.
// It panics on a nil clock: that is a test-wiring bug, not a runtime condition.
func NewInMemoryMindFSWithClock(clock ports.Clock) *InMemoryMindFS {
	if clock == nil {
		panic("testkit: NewInMemoryMindFSWithClock requires a non-nil clock")
	}
	return &InMemoryMindFS{files: make(map[string]memFile), clock: clock}
}

func (fs *InMemoryMindFS) OpenReader(ctx context.Context, relPath string) (io.ReadCloser, error) {
	data, err := fs.ReadFile(ctx, relPath)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (fs *InMemoryMindFS) ReadFile(_ context.Context, relPath string) ([]byte, error) {
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeUser, false)
	if err != nil {
		return nil, err
	}
	fs.mu.RLock()
	defer fs.mu.RUnlock()
	f, ok := fs.files[clean]
	if !ok {
		return nil, ports.ErrFileNotFound
	}
	cp := make([]byte, len(f.data))
	copy(cp, f.data)
	return cp, nil
}

func (fs *InMemoryMindFS) Stat(_ context.Context, relPath string) (ports.FileEntry, error) {
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeUser, false)
	if err != nil {
		return ports.FileEntry{}, err
	}
	fs.mu.RLock()
	defer fs.mu.RUnlock()
	f, ok := fs.files[clean]
	if !ok {
		return ports.FileEntry{}, ports.ErrFileNotFound
	}
	return ports.FileEntry{
		RelPath:   clean,
		SizeBytes: int64(len(f.data)),
		ModTime:   f.modTime,
	}, nil
}

func (fs *InMemoryMindFS) WriteFileAtomic(_ context.Context, relPath string, data []byte, scope ports.WriteScope) error {
	clean, err := ports.NormalizeMindPath(relPath, scope, true)
	if err != nil {
		return err
	}
	cp := make([]byte, len(data))
	copy(cp, data)

	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.files[clean] = memFile{data: cp, modTime: fs.clock.Now()}
	return nil
}

func (fs *InMemoryMindFS) Rename(_ context.Context, oldRelPath, newRelPath string, scope ports.WriteScope) error {
	oldScope := scope
	if strings.HasPrefix(strings.ReplaceAll(strings.TrimSpace(oldRelPath), "\\", "/"), ".braindump/trash/") {
		oldScope = ports.WriteScopeSystem
	}
	oldClean, err := ports.NormalizeMindPath(oldRelPath, oldScope, true)
	if err != nil {
		return err
	}
	newClean, err := ports.NormalizeMindPath(newRelPath, scope, true)
	if err != nil {
		return err
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	f, ok := fs.files[oldClean]
	if !ok {
		return ports.ErrFileNotFound
	}
	delete(fs.files, oldClean)
	fs.files[newClean] = f
	return nil
}

func (fs *InMemoryMindFS) Remove(_ context.Context, relPath string, scope ports.WriteScope) error {
	clean, err := ports.NormalizeMindPath(relPath, scope, true)
	if err != nil {
		return err
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if _, ok := fs.files[clean]; !ok {
		return ports.ErrFileNotFound
	}
	delete(fs.files, clean)
	return nil
}

func (fs *InMemoryMindFS) ListFiles(_ context.Context) ([]ports.FileEntry, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()
	entries := make([]ports.FileEntry, 0, len(fs.files))
	for k, v := range fs.files {
		entries = append(entries, ports.FileEntry{
			RelPath:   k,
			SizeBytes: int64(len(v.data)),
			ModTime:   v.modTime,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].RelPath < entries[j].RelPath
	})
	return entries, nil
}

func (fs *InMemoryMindFS) CreateDir(_ context.Context, relDir string, scope ports.WriteScope) error {
	clean, err := ports.NormalizeMindPath(relDir, scope, true)
	if err != nil {
		return err
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.dirs == nil {
		fs.dirs = make(map[string]bool)
	}
	for dir := clean; dir != "." && dir != ""; dir = path.Dir(dir) {
		fs.dirs[dir] = true
	}
	return nil
}

func (fs *InMemoryMindFS) RemoveDir(_ context.Context, relDir string, scope ports.WriteScope) error {
	clean, err := ports.NormalizeMindPath(relDir, scope, true)
	if err != nil {
		return err
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	prefix := clean + "/"
	found := fs.dirs[clean]
	for f := range fs.files {
		if strings.HasPrefix(f, prefix) {
			found = true
			delete(fs.files, f)
		}
	}
	if !found {
		for d := range fs.dirs {
			if d == clean || strings.HasPrefix(d, prefix) {
				found = true
				break
			}
		}
	}
	if !found {
		return ports.ErrFileNotFound
	}
	for d := range fs.dirs {
		if d == clean || strings.HasPrefix(d, prefix) {
			delete(fs.dirs, d)
		}
	}
	return nil
}

func (fs *InMemoryMindFS) ListDirs(_ context.Context) ([]string, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()
	seen := make(map[string]bool)
	for d := range fs.dirs {
		seen[d] = true
	}
	for f := range fs.files {
		for dir := path.Dir(f); dir != "." && dir != ""; dir = path.Dir(dir) {
			seen[dir] = true
		}
	}
	out := make([]string, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	return out, nil
}

// FakeSecretStore implements ports.SecretStore in memory for explicit DI testing.
type FakeSecretStore struct {
	mu      sync.RWMutex
	secrets map[string]string
}

func NewFakeSecretStore(initial map[string]string) *FakeSecretStore {
	cp := make(map[string]string, len(initial))
	for k, v := range initial {
		cp[k] = v
	}
	return &FakeSecretStore{secrets: cp}
}

func (s *FakeSecretStore) GetSecret(_ context.Context, key string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.secrets[key]
	if !ok {
		return "", ports.ErrSecretNotFound
	}
	return v, nil
}

func (s *FakeSecretStore) SetSecret(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secrets[key] = value
	return nil
}

func (s *FakeSecretStore) DeleteSecret(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(fsSecretMap(s), key)
	return nil
}

func fsSecretMap(s *FakeSecretStore) map[string]string {
	return s.secrets
}

// InMemoryEventBus implements ports.WindowEventBus synchronously in process.
type InMemoryEventBus struct {
	mu          sync.RWMutex
	nextID      uint64
	subscribers map[string]map[uint64]func(any)
}

func NewInMemoryEventBus() *InMemoryEventBus {
	return &InMemoryEventBus{
		subscribers: make(map[string]map[uint64]func(any)),
	}
}

func (b *InMemoryEventBus) Emit(topic string, payload any) {
	b.mu.RLock()
	topicSubs := b.subscribers[topic]
	handlers := make([]func(any), 0, len(topicSubs))
	for _, fn := range topicSubs {
		handlers = append(handlers, fn)
	}
	b.mu.RUnlock()

	for _, fn := range handlers {
		fn(payload)
	}
}

func (b *InMemoryEventBus) Subscribe(topic string, handler func(any)) func() {
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	if b.subscribers[topic] == nil {
		b.subscribers[topic] = make(map[uint64]func(any))
	}
	b.subscribers[topic][id] = handler
	b.mu.Unlock()

	return func() {
		b.mu.Lock()
		delete(b.subscribers[topic], id)
		b.mu.Unlock()
	}
}

// FakeBrowserOpener records validated external URL launches.
type FakeBrowserOpener struct {
	mu   sync.Mutex
	urls []string
}

func NewFakeBrowserOpener() *FakeBrowserOpener {
	return &FakeBrowserOpener{}
}

func (o *FakeBrowserOpener) OpenURL(_ context.Context, rawURL string) error {
	if err := ports.ValidateExternalURL(rawURL); err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.urls = append(o.urls, rawURL)
	return nil
}

func (o *FakeBrowserOpener) OpenedURLs() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	cp := make([]string, len(o.urls))
	copy(cp, o.urls)
	return cp
}
