package mcpserver

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DefaultPort is the server's port. It is fixed because agents store the
// address; EnvPort overrides it.
const (
	DefaultPort = 7071
	EnvPort     = "EIRIN_MCP_PORT"
	// Path is the endpoint agents connect to.
	Path = "/mcp"
)

// Port returns the port from EnvPort, or DefaultPort.
func Port() int {
	if n, err := strconv.Atoi(os.Getenv(EnvPort)); err == nil && n > 0 && n < 65536 {
		return n
	}
	return DefaultPort
}

// URL is the address agents connect to.
func URL(port int) string { return fmt.Sprintf("http://127.0.0.1:%d%s", port, Path) }

// Server serves a Registry's tools on this computer only. It keeps no
// sessions, so agents carry on after Eirin restarts, and an access change
// applies to their next request.
type Server struct {
	Registry *Registry
	// Name, Version and Instructions introduce the server to agents.
	Name, Version, Instructions string

	mu     sync.Mutex
	cfg    Config
	http   *http.Server
	port   int
	levels map[Access]*mcp.Server
}

// Apply starts, stops or updates the server to match cfg.
func (s *Server) Apply(cfg Config, port int) error {
	s.mu.Lock()
	s.cfg = cfg
	running := s.http != nil && s.port == port
	s.mu.Unlock()
	if !cfg.Enabled {
		s.Stop()
		return nil
	}
	if cfg.Token == "" {
		return errors.New("no token")
	}
	if running {
		return nil
	}
	s.Stop()

	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("port %d is not available: %w", port, err)
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	s.mu.Lock()
	s.http, s.port = srv, port
	s.mu.Unlock()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("mcp: server", "err", err)
		}
	}()
	return nil
}

// Running reports whether the server is listening.
func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.http != nil
}

// Stop stops listening; requests in progress get a moment to finish.
func (s *Server) Stop() {
	s.mu.Lock()
	srv := s.http
	s.http = nil
	s.mu.Unlock()
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if srv.Shutdown(ctx) != nil {
		_ = srv.Close()
	}
}

// Handler is the server's HTTP handler: the MCP endpoint behind the token.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle(Path, mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return s.current() },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	))
	// Browsers may not call it at all, whatever they know.
	return http.NewCrossOriginProtection().Handler(s.requireToken(mux))
}

func (s *Server) requireToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		want := s.cfg.Token
		s.mu.Unlock()
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "wrong or missing token: set Eirin up again from its Settings, Agents", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// current returns the MCP server for the access level now set, with only the
// tools it allows.
func (s *Server) current() *mcp.Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	level := s.cfg.Access
	if srv := s.levels[level]; srv != nil {
		return srv
	}
	srv := mcp.NewServer(
		&mcp.Implementation{Name: s.Name, Title: "Eirin", Version: s.Version},
		&mcp.ServerOptions{Instructions: s.Instructions, Capabilities: &mcp.ServerCapabilities{}},
	)
	s.Registry.addTo(srv, level)
	if s.levels == nil {
		s.levels = map[Access]*mcp.Server{}
	}
	s.levels[level] = srv
	return srv
}
