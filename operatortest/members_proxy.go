package operatortest

import (
	"io"
	"net"
	"net/url"
	"sync"
)

type memberProxy struct {
	target  string
	address string

	mu       sync.Mutex
	listener net.Listener
	holding  bool
	conns    []net.Conn
}

func newMemberProxy(host string) (*memberProxy, error) {
	server, err := url.Parse(host)
	if err != nil {
		return nil, err
	}
	p := &memberProxy{target: server.Host}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p.address = listener.Addr().String()
	p.serve(listener)

	return p, nil
}

func (p *memberProxy) serve(listener net.Listener) {
	p.mu.Lock()
	p.listener = listener
	p.mu.Unlock()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			p.accept(listener, conn)
		}
	}()
}

func (p *memberProxy) accept(from net.Listener, conn net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listener != from {
		_ = conn.Close()

		return
	}
	if p.holding {
		p.conns = append(p.conns, conn)

		return
	}
	upstream, err := net.Dial("tcp", p.target)
	if err != nil {
		_ = conn.Close()

		return
	}
	p.conns = append(p.conns, conn, upstream)
	go func() { _, _ = io.Copy(upstream, conn); _ = upstream.Close() }()
	go func() { _, _ = io.Copy(conn, upstream); _ = conn.Close() }()
}

func (p *memberProxy) closeAll() {
	if p.listener != nil {
		_ = p.listener.Close()
		p.listener = nil
	}
	for _, conn := range p.conns {
		_ = conn.Close()
	}
	p.conns = nil
}

func (p *memberProxy) refuse() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.holding = false
	p.closeAll()
}

func (p *memberProxy) hold() error {
	p.refuse()
	p.mu.Lock()
	p.holding = true
	p.mu.Unlock()

	return p.listen()
}

func (p *memberProxy) open() error {
	p.refuse()

	return p.listen()
}

func (p *memberProxy) listen() error {
	listener, err := net.Listen("tcp", p.address)
	if err != nil {
		return err
	}
	p.serve(listener)

	return nil
}
