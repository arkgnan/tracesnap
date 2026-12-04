package adb

import (
	"context"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	addr    string
	adbPath string
}

func NewClient(adbPath string) *Client {
	if adbPath == "" {
		adbPath = "adb"
	}
	return &Client{
		addr:    "127.0.0.1:5037",
		adbPath: adbPath,
	}
}

func (c *Client) dial() (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", c.addr, 2*time.Second)
	if err == nil {
		return conn, nil
	}

	_ = exec.Command(c.adbPath, "start-server").Run()
	return net.DialTimeout("tcp", c.addr, 3*time.Second)
}

func sendPacket(conn net.Conn, payload string) error {
	packet := fmt.Sprintf("%04x%s", len(payload), payload)
	_, err := conn.Write([]byte(packet))
	return err
}

func expectOKAY(conn net.Conn) error {
	status := make([]byte, 4)
	if _, err := io.ReadFull(conn, status); err != nil {
		return err
	}
	switch string(status) {
	case "OKAY":
		return nil
	case "FAIL":
		msg, err := readLengthPrefixed(conn)
		if err != nil {
			return fmt.Errorf("adb fail: %w", err)
		}
		return fmt.Errorf("adb error: %s", msg)
	default:
		return fmt.Errorf("unexpected adb status: %s", string(status))
	}
}

func readLengthPrefixed(r io.Reader) (string, error) {
	lenBuf := make([]byte, 4)
	if _, err := io.ReadFull(r, lenBuf); err != nil {
		return "", err
	}
	n, err := strconv.ParseInt(string(lenBuf), 16, 32)
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

func (c *Client) HostCommand(cmd string) (string, error) {
	conn, err := c.dial()
	if err != nil {
		return "", err
	}
	defer conn.Close()

	if err := sendPacket(conn, cmd); err != nil {
		return "", err
	}
	if err := expectOKAY(conn); err != nil {
		return "", err
	}
	return readLengthPrefixed(conn)
}

func (c *Client) Shell(serial, command string) (string, error) {
	serial = c.resolveActiveSerial(serial)
	conn, err := c.dial()
	if err != nil {
		return "", err
	}
	defer conn.Close()

	if err := sendPacket(conn, "host:transport:"+serial); err != nil {
		return "", err
	}
	if err := expectOKAY(conn); err != nil {
		return "", err
	}
	if err := sendPacket(conn, "shell:"+command); err != nil {
		return "", err
	}
	if err := expectOKAY(conn); err != nil {
		return "", err
	}
	out, err := io.ReadAll(conn)
	return string(out), err
}

func (c *Client) ForwardAbstractSocket(serial, abstractName string) (int, error) {
	// Pakai ulang port forward yang sudah ada jika soket sudah diteruskan sebelumnya
	if existing, err := c.HostCommand(fmt.Sprintf("host-serial:%s:list-forward", serial)); err == nil {
		target := "localabstract:" + abstractName
		for _, line := range strings.Split(existing, "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 3 && fields[2] == target && strings.HasPrefix(fields[1], "tcp:") {
				if port, err := strconv.Atoi(strings.TrimPrefix(fields[1], "tcp:")); err == nil && port > 0 {
					return port, nil
				}
			}
		}
	}

	conn, err := c.dial()
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	cmd := fmt.Sprintf("host-serial:%s:forward:tcp:0;localabstract:%s", serial, abstractName)
	if err := sendPacket(conn, cmd); err != nil {
		return 0, err
	}
	// Server ADB mengirim OKAY dua kali (router + forward handler) sebelum nomor port
	if err := expectOKAY(conn); err != nil {
		return 0, err
	}
	if err := expectOKAY(conn); err != nil {
		return 0, err
	}
	portStr, err := readLengthPrefixed(conn)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(portStr))
}

func (c *Client) ReversePort(serial string, localPort, remotePort int) error {
	serial = c.resolveActiveSerial(serial)
	conn, err := c.dial()
	if err != nil {
		return err
	}
	defer conn.Close()

	if err := sendPacket(conn, "host:transport:"+serial); err != nil {
		return err
	}
	if err := expectOKAY(conn); err != nil {
		return err
	}
	cmd := fmt.Sprintf("reverse:forward:tcp:%d;tcp:%d", remotePort, localPort)
	if err := sendPacket(conn, cmd); err != nil {
		return err
	}
	if err := expectOKAY(conn); err != nil {
		return err
	}
	return expectOKAY(conn)
}

func (c *Client) resolveActiveSerial(serial string) string {
	raw, err := c.HostCommand("host:devices")
	if err != nil {
		return serial
	}

	var fallback string
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[1] != "device" {
			continue
		}
		if fields[0] == serial {
			return serial // Masih aktif dengan ID yang sama
		}
		if fallback == "" {
			fallback = fields[0]
		}
	}

	// Jika ID mDNS lama berubah, pakai transport aktif perangkat jika hanya 1 perangkat terhubung
	if fallback != "" && strings.Contains(serial, "_adb-tls-connect._tcp") {
		return fallback
	}
	return serial
}

// RestartServer menjalankan adb kill-server lalu adb start-server untuk memicu ulang dialog izin USB Debugging di ponsel
func (c *Client) RestartServer(ctx context.Context) error {
	if c.adbPath == "" {
		return fmt.Errorf("binary adb tidak ditemukan")
	}

	killCmd := exec.CommandContext(ctx, c.adbPath, "kill-server")
	_ = killCmd.Run()

	time.Sleep(400 * time.Millisecond)

	startCmd := exec.CommandContext(ctx, c.adbPath, "start-server")
	if out, err := startCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("gagal menjalankan adb start-server: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	return nil
}
