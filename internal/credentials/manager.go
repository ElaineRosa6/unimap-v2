package credentials

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

type Manager struct {
	store    *Store
	registry *engine.EngineRegistry
	proxyURL string
	baseURLs map[string]string
	mu       sync.Mutex
	records  map[string]Record
	stop     chan struct{}
	done     chan struct{}
}

type validationError struct{ message string }

func (e validationError) Error() string    { return e.message }
func (e validationError) BadRequest() bool { return true }

func invalid(format string, args ...interface{}) error {
	return validationError{message: fmt.Sprintf(format, args...)}
}

func NewManager(store *Store, registry *engine.EngineRegistry, proxyURL string, configuredBaseURLs ...map[string]string) (*Manager, error) {
	records, err := store.Load()
	if err != nil {
		return nil, err
	}
	baseURLs := make(map[string]string)
	if len(configuredBaseURLs) > 0 {
		for name, baseURL := range configuredBaseURLs[0] {
			baseURLs[normalizeEngine(name)] = strings.TrimSpace(baseURL)
		}
	}
	m := &Manager{store: store, registry: registry, proxyURL: proxyURL, baseURLs: baseURLs, records: records, stop: make(chan struct{}), done: make(chan struct{})}
	changed := false
	for name, record := range records {
		if record.Expired(time.Now()) {
			delete(records, name)
			changed = true
			continue
		}
		if !registry.HasAdapter(name) {
			continue
		}
		adapter, buildErr := m.buildAdapter(record)
		if buildErr != nil {
			return nil, fmt.Errorf("restore %s credentials: %w", name, buildErr)
		}
		adapter.SetProxy(proxyURL)
		registry.Register(name, adapter)
	}
	if changed {
		if err := store.Save(records); err != nil {
			return nil, err
		}
	}
	go m.expiryLoop()
	return m, nil
}

func (m *Manager) Close() {
	select {
	case <-m.stop:
		return
	default:
		close(m.stop)
		<-m.done
	}
}

func (m *Manager) SetAPIKey(_ context.Context, engineName, apiKey, email string) error {
	record := Record{Engine: normalizeEngine(engineName), Method: "api_key", APIKey: strings.TrimSpace(apiKey), Email: strings.TrimSpace(email), UpdatedAt: time.Now().UTC()}
	if record.APIKey == "" {
		return invalid("api_key is required")
	}
	if record.Engine == "fofa" && engine.FofaRequiresEmail(m.baseURLs["fofa"]) && record.Email == "" {
		return invalid("email is required for official fofa API authentication")
	}
	return m.set(record)
}

func (m *Manager) SetCookies(_ context.Context, engineName string, cookies []engine.CookieConfig, ttl time.Duration) error {
	if len(cookies) == 0 {
		return invalid("cookies are required")
	}
	for i := range cookies {
		cookies[i].Name = strings.TrimSpace(cookies[i].Name)
		cookies[i].Domain = strings.TrimSpace(cookies[i].Domain)
		if cookies[i].Name == "" || cookies[i].Value == "" || cookies[i].Domain == "" {
			return invalid("each cookie requires a non-empty name, value, and domain")
		}
		if cookies[i].Path == "" {
			cookies[i].Path = "/"
		}
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	record := Record{Engine: normalizeEngine(engineName), Method: "cookie", Cookies: cookies, ExpiresAt: time.Now().UTC().Add(ttl), UpdatedAt: time.Now().UTC()}
	return m.set(record)
}

func (m *Manager) set(record Record) error {
	adapter, err := m.buildAdapter(record)
	if err != nil {
		return err
	}
	adapter.SetProxy(m.proxyURL)
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make(map[string]Record, len(m.records)+1)
	for name, existing := range m.records {
		next[name] = existing
	}
	next[record.Engine] = record
	if err := m.store.Save(next); err != nil {
		return err
	}
	m.records = next
	m.registry.Register(record.Engine, adapter)
	return nil
}

func (m *Manager) expiryLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer close(m.done)
	for {
		select {
		case <-ticker.C:
			m.removeExpired(time.Now())
		case <-m.stop:
			return
		}
	}
}

func (m *Manager) removeExpired(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make(map[string]Record, len(m.records))
	expired := make([]string, 0)
	changed := false
	for name, record := range m.records {
		if record.Expired(now) {
			changed = true
			expired = append(expired, name)
			continue
		}
		next[name] = record
	}
	if changed {
		_ = m.store.Save(next)
		for _, name := range expired {
			m.registry.Register(name, m.emptyAdapter(name))
		}
		m.records = next
	}
}

func normalizeEngine(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

func (m *Manager) buildAdapter(record Record) (engine.EngineAdapter, error) {
	name := normalizeEngine(record.Engine)
	if record.Method == "cookie" {
		switch name {
		case "fofa":
			return engine.NewFofaAdapterWithCookie(record.Cookies), nil
		case "hunter":
			return engine.NewHunterAdapterWithCookie(record.Cookies), nil
		case "quake":
			return engine.NewQuakeAdapterWithCookie(record.Cookies), nil
		case "zoomeye":
			return engine.NewZoomEyeAdapterWithCookie(record.Cookies), nil
		case "shodan":
			return nil, invalid("shodan does not support cookie authentication")
		default:
			return nil, invalid("unsupported engine %q", name)
		}
	}
	switch name {
	case "fofa":
		return engine.NewFofaAdapterWithBaseURL(record.APIKey, record.Email, m.baseURLs["fofa"]), nil
	case "hunter":
		return engine.NewHunterAdapter(record.APIKey), nil
	case "quake":
		return engine.NewQuakeAdapter(record.APIKey), nil
	case "zoomeye":
		return engine.NewZoomEyeAdapter(record.APIKey), nil
	case "shodan":
		return engine.NewShodanAdapter(record.APIKey), nil
	default:
		return nil, invalid("unsupported engine %q", name)
	}
}

func (m *Manager) emptyAdapter(name string) engine.EngineAdapter {
	adapter, _ := m.buildAdapter(Record{Engine: name, Method: "api_key"})
	return adapter
}
