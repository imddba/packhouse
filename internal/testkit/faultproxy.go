package testkit

import (
	"io"
	"net"
	"net/url"
	"sync"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
)

type faultMode int

const (
	modePass faultMode = iota
	modeCut
	modeHang
)

type FaultProxy struct {
	Addr    string
	target  string
	ln      net.Listener
	mu      sync.Mutex
	mode    faultMode
	clients map[net.Conn]struct{}
	servers map[net.Conn]struct{}
	held    map[net.Conn]struct{}
}

func NewFaultProxy(t testing.TB, target string) *FaultProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for fault proxy: %v", err)
	}
	p := &FaultProxy{
		Addr: ln.Addr().String(), target: target, ln: ln,
		clients: map[net.Conn]struct{}{}, servers: map[net.Conn]struct{}{}, held: map[net.Conn]struct{}{},
	}
	go p.accept()
	t.Cleanup(func() {
		_ = ln.Close()
		p.Cut()
	})
	return p
}

func (p *FaultProxy) accept() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		mode := p.mode
		switch mode {
		case modeCut:
			_ = c.Close()
		case modeHang:
			p.held[c] = struct{}{}
		default:
			p.clients[c] = struct{}{}
		}
		p.mu.Unlock()
		if mode == modePass {
			go p.forward(c)
		}
	}
}

func (p *FaultProxy) forward(client net.Conn) {
	server, err := net.Dial("tcp", p.target)
	p.mu.Lock()
	if err != nil || p.mode != modePass {
		delete(p.clients, client)
		p.mu.Unlock()
		_ = client.Close()
		if server != nil {
			_ = server.Close()
		}
		return
	}
	p.servers[server] = struct{}{}
	p.mu.Unlock()
	done := make(chan struct{}, 2)
	pipe := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		done <- struct{}{}
	}
	go pipe(server, client)
	go pipe(client, server)
	<-done
	_ = server.Close()
	p.mu.Lock()
	delete(p.servers, server)
	delete(p.clients, client)
	hang := p.mode == modeHang
	if hang {
		p.held[client] = struct{}{}
	}
	p.mu.Unlock()
	if !hang {
		_ = client.Close()
	}
}

func (p *FaultProxy) switchTo(mode faultMode, closeClients bool) {
	p.mu.Lock()
	p.mode = mode
	var doomed []net.Conn
	for c := range p.servers {
		doomed = append(doomed, c)
	}
	if closeClients {
		for c := range p.clients {
			doomed = append(doomed, c)
		}
	}
	if mode != modeHang {
		for c := range p.held {
			doomed = append(doomed, c)
		}
		p.held = map[net.Conn]struct{}{}
	}
	p.mu.Unlock()
	for _, c := range doomed {
		_ = c.Close()
	}
}

func (p *FaultProxy) Cut() {
	p.switchTo(modeCut, true)
}

func (p *FaultProxy) Hang() {
	p.switchTo(modeHang, false)
}

func (p *FaultProxy) Restore() {
	p.mu.Lock()
	p.mode = modePass
	held := p.held
	p.held = map[net.Conn]struct{}{}
	p.mu.Unlock()
	for c := range held {
		_ = c.Close()
	}
}

func DatabaseAddr(t testing.TB) string {
	t.Helper()
	kind := databaseKinds[Driver()]
	admin := requireEnv(t, kind.env)
	if Driver() == "mysql" {
		cfg, err := mysqldriver.ParseDSN(admin)
		if err != nil {
			t.Fatalf("parse %s: %v", kind.env, err)
		}
		return cfg.Addr
	}
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("parse %s: %v", kind.env, err)
	}
	return u.Host
}

func DSNVia(t testing.TB, dsn, addr string) string {
	t.Helper()
	if Driver() == "mysql" {
		cfg, err := mysqldriver.ParseDSN(dsn)
		if err != nil {
			t.Fatalf("parse dsn: %v", err)
		}
		cfg.Addr = addr
		return cfg.FormatDSN()
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	u.Host = addr
	return u.String()
}

func S3Addr(t testing.TB) string {
	t.Helper()
	u, err := url.Parse(requireEnv(t, EnvS3Endpoint))
	if err != nil {
		t.Fatalf("parse %s: %v", EnvS3Endpoint, err)
	}
	return u.Host
}

func HostOf(t testing.TB, rawURL string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse %s: %v", rawURL, err)
	}
	return u.Host
}
