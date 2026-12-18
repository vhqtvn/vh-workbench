package cli

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/vhqtvn/vh-workbench/internal/web"
)

func cmdServe(c *ctx, args []string) error {
	fs := c.flags("serve")
	addr := fs.String("addr", "127.0.0.1:7878", "TCP address to listen on")
	socket := fs.String("socket", "", "listen on this unix socket instead (for a reverse proxy such as a VH-Solara view)")
	var hosts multiFlag
	fs.Var(&hosts, "allow-host", "additional Host header value to accept (repeatable), e.g. a tailnet name")
	if _, _, err := c.parse(args); err != nil {
		return err
	}
	var ln net.Listener
	var err error
	var srv *web.Server
	where := ""
	if *socket != "" {
		p := *socket
		if !filepath.IsAbs(p) {
			p = filepath.Join(c.cwd(), p)
		}
		var release func()
		if ln, release, err = listenUnix(p); err != nil {
			return err
		}
		defer release()
		// Whoever can open the socket is trusted to have authenticated the request.
		srv, where = web.New(c.home, nil), "unix:"+p
	} else {
		if ln, err = net.Listen("tcp", *addr); err != nil {
			return err
		}
		host, _, _ := net.SplitHostPort(*addr)
		allowed := append([]string{"127.0.0.1", "localhost", "::1"}, hosts...)
		if ip := net.ParseIP(host); host != "" && (ip == nil || !ip.IsLoopback()) && !ip.IsUnspecified() {
			allowed = append(allowed, host)
		}
		if ip := net.ParseIP(host); host == "" || (ip != nil && !ip.IsLoopback()) {
			fmt.Fprintln(c.errw, "vhwb: WARNING: listening beyond loopback. There is no login: anyone who can reach this address can read and change your work.")
		}
		srv, where = web.New(c.home, allowed), "http://"+ln.Addr().String()+"/"
	}
	fmt.Fprintf(c.errw, "vhwb: serving %s from %s (Ctrl-C to stop; nothing else depends on this process)\n", where, c.home.Root)
	hs := &http.Server{Handler: srv.Handler()}
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)
	go func() { <-done; hs.Close() }()
	if err := hs.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// listenUnix listens on a unix socket at p, deciding deliberately what to do
// with whatever is already there.
//
// Ownership of the path is an exclusive lock on p+".lock", held for the life
// of the server; the kernel releases it however the process ends. So:
// another live server holds the lock and this one refuses rather than
// replacing its socket; a socket left by a killed server is stale exactly
// when the lock can be taken and nothing answers on it, and is removed; anything at p that is not a
// socket is never removed. The lock file itself is left in place: removing
// it would let a third process lock a different file for the same path.
func listenUnix(p string) (net.Listener, func(), error) {
	// sun_path is a fixed array (104 bytes on macOS, 108 on Linux) including
	// the terminating NUL; bind's own error for a longer path is EINVAL.
	if max := len(syscall.RawSockaddrUnix{}.Path) - 1; len(p) > max {
		return nil, nil, fmt.Errorf("socket path is %d bytes; this system allows at most %d: %s\nchoose a shorter path, for example under /tmp", len(p), max, p)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, nil, err
	}
	lock, err := os.OpenFile(p+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if err == syscall.EWOULDBLOCK {
			return nil, nil, fmt.Errorf("another vhwb serve is already serving %s; stop it first (this one will not replace its socket)", p)
		}
		return nil, nil, fmt.Errorf("locking %s.lock: %w", p, err)
	}
	if st, err := os.Lstat(p); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			lock.Close()
			return nil, nil, fmt.Errorf("%s exists and is not a socket; it was left untouched — choose another path", p)
		}
		// The lock proves no vhwb holding it serves here, not that nothing
		// does: a vhwb from before the lock, or another program, may be
		// listening. Only a socket nobody answers on is stale.
		conn, err := net.DialTimeout("unix", p, time.Second)
		if err == nil {
			conn.Close()
			lock.Close()
			return nil, nil, fmt.Errorf("something is already listening on %s (not holding vhwb's lock: another program or an older vhwb); it was left alone", p)
		}
		// Only "connection refused" proves a stream socket with nobody
		// behind it. A datagram socket in use answers a stream dial with
		// EPROTOTYPE, a busy listener may time out: neither is stale.
		if !errors.Is(err, syscall.ECONNREFUSED) {
			lock.Close()
			return nil, nil, fmt.Errorf("%s is a socket that could not be shown to be unused (%v); it was left alone — remove it yourself if you know it is stale", p, err)
		}
		// Remove it only if it is still the file that was probed.
		if again, err := os.Lstat(p); err == nil && os.SameFile(st, again) {
			os.Remove(p)
		}
	}
	ln, err := net.Listen("unix", p)
	if err != nil {
		lock.Close()
		return nil, nil, err
	}
	os.Chmod(p, 0o600)
	release := func() {
		ln.Close() // unlinks the socket this process created
		lock.Close()
	}
	return ln, release, nil
}
