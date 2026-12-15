package fetch

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Anonymous passive FTP for public distfiles. Use the control connection's
// peer for both sockets, including when an IPv4 server only supports PASV.
// A successful data EOF still requires a positive final control reply.
func transferFTP(ctx context.Context, u *url.URL, receive func(io.Reader) error) error {
	if u.Hostname() == "" || u.User != nil || u.RawQuery != "" {
		return fmt.Errorf("expected an anonymous FTP URL without a query")
	}
	path := strings.TrimSuffix(strings.TrimPrefix(u.EscapedPath(), "/"), ";type=i")
	parts := strings.Split(path, "/")
	for i, s := range parts {
		name, err := url.PathUnescape(s)
		if err != nil || strings.ContainsAny(name, "\x00\r\n") || i == len(parts)-1 && name == "" {
			return fmt.Errorf("invalid FTP path")
		}
		parts[i] = name
	}
	port := u.Port()
	if port == "" {
		port = "21"
	}
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c := ftpControl{conn: conn, reader: textproto.NewReader(bufio.NewReader(io.LimitReader(conn, 64<<10)))}
	if _, _, err := c.exchange("", 220); err != nil {
		return err
	}
	code, _, err := c.exchange("USER anonymous", 230, 331)
	if err != nil {
		return err
	}
	if code == 331 {
		if _, _, err := c.exchange("PASS anonymous@", 230); err != nil {
			return err
		}
	}
	if _, _, err := c.exchange("TYPE I", 200); err != nil {
		return err
	}
	for _, dir := range parts[:len(parts)-1] {
		if dir != "" {
			if _, _, err := c.exchange("CWD "+dir, 250); err != nil {
				return err
			}
		}
	}
	peer := conn.RemoteAddr().(*net.TCPAddr)
	dataPort, err := c.passivePort(peer.IP.To4() != nil)
	if err != nil {
		return err
	}
	addr := net.TCPAddr{IP: peer.IP, Zone: peer.Zone, Port: dataPort}
	data, err := dialer.DialContext(ctx, "tcp", addr.String())
	if err != nil {
		return err
	}
	defer data.Close()
	stopData := context.AfterFunc(ctx, func() { data.Close() })
	defer stopData()
	if _, _, err := c.exchange("RETR "+parts[len(parts)-1], 125, 150); err != nil {
		return err
	}
	if err := receive(data); err != nil {
		return err
	}
	if err := data.Close(); err != nil {
		return err
	}
	_, _, err = c.exchange("", 226, 250)
	return err
}

type ftpControl struct {
	conn   net.Conn
	reader *textproto.Reader
}

func (c ftpControl) exchange(command string, valid ...int) (int, string, error) {
	if command != "" {
		if _, err := io.WriteString(c.conn, command+"\r\n"); err != nil {
			return 0, "", err
		}
	}
	code, msg, err := c.reader.ReadResponse(0)
	if err != nil {
		return 0, "", fmt.Errorf("FTP response: %w", err)
	}
	if !slices.Contains(valid, code) {
		verb, _, _ := strings.Cut(command, " ")
		return code, "", fmt.Errorf("FTP %s returned %d", verb, code)
	}
	return code, msg, nil
}

func (c ftpControl) passivePort(ipv4 bool) (int, error) {
	code, msg, err := c.exchange("EPSV", 229)
	if err != nil && ipv4 && code >= 500 {
		code, msg, err = c.exchange("PASV", 227)
	}
	if err != nil {
		return 0, err
	}
	return parsePassivePort(code, msg)
}

func parsePassivePort(code int, msg string) (int, error) {
	_, fields, open := strings.Cut(msg, "(")
	fields, _, closeParen := strings.Cut(fields, ")")
	invalid := fmt.Errorf("invalid FTP %d passive port", code)
	if !open || !closeParen || len(fields) < 5 {
		return 0, invalid
	}
	if code == 229 {
		// RFC 2428 allows delimiters other than '|'.
		d := fields[0]
		if d < 33 || d > 126 || fields[1] != d || fields[2] != d || fields[len(fields)-1] != d {
			return 0, invalid
		}
		port, err := strconv.ParseUint(fields[3:len(fields)-1], 10, 16)
		if err != nil || port == 0 {
			return 0, invalid
		}
		return int(port), nil
	}
	numbers := strings.Split(fields, ",")
	if code != 227 || len(numbers) != 6 {
		return 0, invalid
	}
	port := 0
	for i, s := range numbers {
		value, err := strconv.ParseUint(strings.TrimSpace(s), 10, 8)
		if err != nil {
			return 0, invalid
		}
		if i >= 4 {
			port = port*256 + int(value)
		}
	}
	if port == 0 {
		return 0, invalid
	}
	return port, nil
}
