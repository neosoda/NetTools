package ssh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
)

// ProbeHostKey runs an SSH key exchange with host:port, checks the presented
// host key with HostKeyVerifier and returns it, without authenticating. It
// lets an external SSH client (the Netmiko gateway) be pinned to the exact key
// NetTools verified.
func ProbeHostKey(ctx context.Context, host string, port int, timeout time.Duration) (ssh.PublicKey, error) {
	if port == 0 {
		port = 22
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	var key ssh.PublicKey
	var verifyErr error
	cfg := &ssh.ClientConfig{
		User:   "nettools-hostkey-probe",
		Config: deviceAlgorithms(),
		HostKeyCallback: func(hostname string, remote net.Addr, k ssh.PublicKey) error {
			key = k
			verifyErr = hostKeyCallback(fmt.Sprintf("%s:%d", host, port), remote, k)
			return verifyErr
		},
		Timeout: timeout,
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err == nil {
		// The server accepted an unauthenticated session: the key exchange
		// completed, which is all that is needed.
		go ssh.DiscardRequests(reqs)
		go func() {
			for ch := range chans {
				_ = ch.Reject(ssh.Prohibited, "probe")
			}
		}()
		c.Close()
	}
	if verifyErr != nil {
		return nil, verifyErr
	}
	if key == nil {
		if err == nil {
			err = errors.New("no host key received")
		}
		return nil, fmt.Errorf("SSH key exchange with %s failed: %w", addr, err)
	}
	return key, nil
}
