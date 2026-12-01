package persistence

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/sys/unix"
)

func configureMigrationDial(d *mysql.Config) {
	d.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if !errors.Is(err, syscall.EHOSTUNREACH) || ctx.Err() != nil {
			return conn, err
		}
		host, port, splitErr := net.SplitHostPort(addr)
		if splitErr != nil || !net.ParseIP(host).IsPrivate() {
			return nil, err
		}
		// macOS can return EHOSTUNREACH for a Go binary even when its system
		// netcat can reach the LAN. Keep the driver's TLS and auth end-to-end.
		return dialMigrationRelay(host, port, d.Timeout)
	}
}

func dialMigrationRelay(host, port string, dialTimeout time.Duration) (net.Conn, error) {
	syscall.ForkLock.RLock()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(fds[0])
		unix.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	client := os.NewFile(uintptr(fds[0]), "migration-client")
	child := os.NewFile(uintptr(fds[1]), "migration-netcat")
	defer client.Close()
	defer child.Close()
	relay, err := net.FileConn(client)
	if err != nil {
		return nil, err
	}
	timeout := max(1, int((dialTimeout+time.Second-1)/time.Second))
	cmd := exec.Command("/usr/bin/nc", "-G", strconv.Itoa(timeout), host, port)
	cmd.Env = []string{}
	cmd.Stdin, cmd.Stdout = child, child
	if err := cmd.Start(); err != nil {
		relay.Close()
		return nil, err
	}
	go cmd.Wait()
	return &migrationRelay{Conn: relay, process: cmd.Process}, nil
}

type migrationRelay struct {
	net.Conn
	process *os.Process
}

func (r *migrationRelay) Close() error {
	err := r.Conn.Close()
	// nc can keep waiting for the remote peer after local EOF. Terminate it
	// when the driver discards the socket; the waiter reaps it.
	_ = r.process.Kill()
	return err
}
