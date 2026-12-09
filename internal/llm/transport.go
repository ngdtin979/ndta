// Package llm provides an OpenAI-compatible SSE client with Termux DNS/TLS support.
package llm

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// NewHTTPClient creates an HTTP client whose DNS resolver and TLS CA roots work
// seamlessly across standard Linux, macOS, Windows, Ubuntu proot, and native Termux.
func NewHTTPClient(dialTimeout time.Duration) *http.Client {
	return &http.Client{
		Transport: newTransport(dialTimeout),
	}
}

func newTransport(dialTimeout time.Duration) *http.Transport {
	resolver := buildResolver()
	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: 30 * time.Second,
		Resolver:  resolver,
	}

	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig: &tls.Config{
			RootCAs:    buildRootCAs(),
			MinVersion: tls.VersionTLS12,
		},
	}
}

func buildResolver() *net.Resolver {
	if _, err := os.Stat("/etc/resolv.conf"); err == nil {
		return net.DefaultResolver
	}

	servers := readResolvConf("/data/data/com.termux/files/usr/etc/resolv.conf")
	if len(servers) == 0 {
		servers = []string{"1.1.1.1:53", "8.8.8.8:53"}
	}

	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 4 * time.Second}
			var lastErr error
			for _, srv := range servers {
				conn, err := d.DialContext(ctx, network, srv)
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
}

func readResolvConf(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var servers []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "nameserver" {
			ip := fields[1]
			if !strings.Contains(ip, ":") {
				ip += ":53"
			} else if !strings.HasPrefix(ip, "[") {
				ip = "[" + ip + "]:53"
			}
			servers = append(servers, ip)
		}
	}
	return servers
}

func buildRootCAs() *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}

	bundlePaths := []string{
		"/data/data/com.termux/files/usr/etc/tls/cert.pem",
		"/etc/ssl/certs/ca-certificates.crt",
		"/etc/ssl/cert.pem",
	}
	for _, path := range bundlePaths {
		if data, err := os.ReadFile(path); err == nil {
			pool.AppendCertsFromPEM(data)
		}
	}

	const androidCACertsDir = "/system/etc/security/cacerts"
	if entries, err := os.ReadDir(androidCACertsDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			if data, err := os.ReadFile(filepath.Join(androidCACertsDir, entry.Name())); err == nil {
				pool.AppendCertsFromPEM(data)
			}
		}
	}
	return pool
}
