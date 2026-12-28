package direct

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DiscoverPublicIPv6 返回本机所有公网全局单播 IPv6 地址（过滤回环、链路本地、ULA 与隧道过渡地址）。
func DiscoverPublicIPv6() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil || ip.To4() != nil {
			continue
		}
		ip16 := ip.To16()
		if ip16 == nil || !isPublicIPv6(ip16) {
			continue
		}
		s := ip16.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
		if len(out) >= 4 {
			break
		}
	}
	return out
}

func isPublicIPv6(ip net.IP) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	// 排除 Teredo (2001:0000::/32) 与 6to4 (2002::/16)
	if ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x00 && ip[3] == 0x00 {
		return false
	}
	if ip[0] == 0x20 && ip[1] == 0x02 {
		return false
	}
	return true
}

func isPublicIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4.IsLoopback() || v4.IsPrivate() || v4.IsLinkLocalUnicast() || v4.IsMulticast() || v4.IsUnspecified() {
		return false
	}
	// 排除 RFC 6598 CGNAT (100.64.0.0/10)
	if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return false
	}
	return true
}

// UPnPMapping 表示一条已建立的路由器 UPnP TCP 端口映射。
type UPnPMapping struct {
	controlURL   string
	serviceType  string
	externalIP   string
	externalPort int
	localPort    int
	client       *http.Client
	mu           sync.Mutex
	closed       bool
}

// ExternalAddr 返回公网 IPv4:Port 地址（未映射或处于 CGNAT 后为空）。
func (m *UPnPMapping) ExternalAddr() string {
	if m == nil || m.externalIP == "" || m.externalPort <= 0 {
		return ""
	}
	return net.JoinHostPort(m.externalIP, strconv.Itoa(m.externalPort))
}

// Close 尽力向路由器发送 DeletePortMapping 清理映射。
func (m *UPnPMapping) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	body := fmt.Sprintf(`<u:DeletePortMapping xmlns:u="%s"><NewRemoteHost></NewRemoteHost><NewExternalPort>%d</NewExternalPort><NewProtocol>TCP</NewProtocol></u:DeletePortMapping>`,
		m.serviceType, m.externalPort)
	_, _ = soapCall(ctx, m.client, m.controlURL, m.serviceType, "DeletePortMapping", body)
	return nil
}

// MapTCPPort 通过纯 Go 标准库 SSDP + SOAP 尝试在局域网路由器上为 localPort 创建 TCP 端口映射。
func MapTCPPort(ctx context.Context, localPort int) (*UPnPMapping, error) {
	if localPort <= 0 || localPort > 65535 {
		return nil, errors.New("无效的本地端口")
	}
	locURL, err := ssdpDiscoverIGD(ctx, 1500*time.Millisecond)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 2500 * time.Millisecond}
	controlURL, serviceType, err := fetchIGDControlURL(ctx, client, locURL)
	if err != nil {
		return nil, err
	}
	extIP, err := upnpGetExternalIP(ctx, client, controlURL, serviceType)
	if err != nil {
		return nil, err
	}
	parsedIP := net.ParseIP(strings.TrimSpace(extIP))
	if !isPublicIPv4(parsedIP) {
		return nil, fmt.Errorf("路由器外网地址非公网 IPv4（可能位于 CGNAT 后）: %s", extIP)
	}
	localIP, err := outboundIPFor(locURL)
	if err != nil {
		return nil, err
	}
	extPort := localPort
	addBody := fmt.Sprintf(
		`<u:AddPortMapping xmlns:u="%s"><NewRemoteHost></NewRemoteHost><NewExternalPort>%d</NewExternalPort><NewProtocol>TCP</NewProtocol><NewInternalPort>%d</NewInternalPort><NewInternalClient>%s</NewInternalClient><NewEnabled>1</NewEnabled><NewPortMappingDescription>multi-share</NewPortMappingDescription><NewLeaseDuration>3600</NewLeaseDuration></u:AddPortMapping>`,
		serviceType, extPort, localPort, localIP,
	)
	if _, err := soapCall(ctx, client, controlURL, serviceType, "AddPortMapping", addBody); err != nil {
		return nil, err
	}
	return &UPnPMapping{
		controlURL:   controlURL,
		serviceType:  serviceType,
		externalIP:   parsedIP.To4().String(),
		externalPort: extPort,
		localPort:    localPort,
		client:       client,
	}, nil
}

func ssdpDiscoverIGD(ctx context.Context, timeout time.Duration) (string, error) {
	conn, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return "", err
	}
	defer conn.Close()

	dst, err := net.ResolveUDPAddr("udp4", "239.255.255.250:1900")
	if err != nil {
		return "", err
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	targets := []string{
		"urn:schemas-upnp-org:device:InternetGatewayDevice:1",
		"urn:schemas-upnp-org:service:WANIPConnection:1",
		"urn:schemas-upnp-org:service:WANPPPConnection:1",
	}
	for _, st := range targets {
		req := fmt.Sprintf("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: %s\r\n\r\n", st)
		_, _ = conn.WriteTo([]byte(req), dst)
	}

	buf := make([]byte, 2048)
	for {
		n, _, err := conn.ReadFrom(buf)
		if err != nil {
			return "", err
		}
		text := string(buf[:n])
		for _, line := range strings.Split(text, "\r\n") {
			if len(line) > 9 && strings.EqualFold(line[:9], "location:") {
				loc := strings.TrimSpace(line[9:])
				if strings.HasPrefix(strings.ToLower(loc), "http://") {
					return loc, nil
				}
			}
		}
	}
}

type igdRoot struct {
	Device igdDevice `xml:"device"`
}

type igdDevice struct {
	Services []igdService `xml:"serviceList>service"`
	Devices  []igdDevice  `xml:"deviceList>device"`
}

type igdService struct {
	ServiceType string `xml:"serviceType"`
	ControlURL  string `xml:"controlURL"`
}

func findWANService(d igdDevice) (controlURL, serviceType string) {
	for _, s := range d.Services {
		switch s.ServiceType {
		case "urn:schemas-upnp-org:service:WANIPConnection:2",
			"urn:schemas-upnp-org:service:WANIPConnection:1",
			"urn:schemas-upnp-org:service:WANPPPConnection:1":
			if s.ControlURL != "" {
				return s.ControlURL, s.ServiceType
			}
		}
	}
	for _, sub := range d.Devices {
		if cu, st := findWANService(sub); cu != "" {
			return cu, st
		}
	}
	return "", ""
}

func fetchIGDControlURL(ctx context.Context, client *http.Client, locURL string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, locURL, nil)
	if err != nil {
		return "", "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("IGD 描述请求失败: %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", "", err
	}
	var root igdRoot
	if err := xml.Unmarshal(raw, &root); err != nil {
		return "", "", err
	}
	cu, st := findWANService(root.Device)
	if cu == "" {
		return "", "", errors.New("未在路由器 IGD 中找到 WANIPConnection/WANPPPConnection 服务")
	}
	base, err := url.Parse(locURL)
	if err != nil {
		return "", "", err
	}
	ref, err := url.Parse(cu)
	if err != nil {
		return "", "", err
	}
	return base.ResolveReference(ref).String(), st, nil
}

func upnpGetExternalIP(ctx context.Context, client *http.Client, controlURL, serviceType string) (string, error) {
	body := fmt.Sprintf(`<u:GetExternalIPAddress xmlns:u="%s"></u:GetExternalIPAddress>`, serviceType)
	respRaw, err := soapCall(ctx, client, controlURL, serviceType, "GetExternalIPAddress", body)
	if err != nil {
		return "", err
	}
	var parsed struct {
		IP string `xml:"Body>GetExternalIPAddressResponse>NewExternalIPAddress"`
	}
	if err := xml.Unmarshal(respRaw, &parsed); err != nil {
		return "", err
	}
	if parsed.IP == "" {
		return "", errors.New("路由器返回空外网 IP")
	}
	return parsed.IP, nil
}

func soapCall(ctx context.Context, client *http.Client, controlURL, serviceType, action, innerXML string) ([]byte, error) {
	env := fmt.Sprintf(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>%s</s:Body></s:Envelope>`, innerXML)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, controlURL, bytes.NewBufferString(env))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", fmt.Sprintf(`"%s#%s"`, serviceType, action))
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("UPnP %s 失败: %s", action, resp.Status)
	}
	return raw, nil
}

func outboundIPFor(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":80"
	}
	conn, err := net.DialTimeout("udp4", host, time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.IP.To4() == nil {
		return "", errors.New("无法解析本机局域网 IPv4")
	}
	return addr.IP.To4().String(), nil
}
