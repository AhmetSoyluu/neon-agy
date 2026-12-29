package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

var errSource = errors.New("kaynak güvenle açılamadı")
var webLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var updateDate = regexp.MustCompile(`(?i)\b(?:last updated|updated on|published on|son güncelleme)\s*:?\s*(\d{4}-\d{2}-\d{2})\b`)

func publicSource(raw string) bool {
	if len(raw) > 2048 || credentialRule(raw) != "" || strings.ContainsAny(raw, "?#\\\x00\r\n") {
		return false
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() || len(u.Host) > 253 || strings.ContainsAny(u.Path, "\x00\r\n\\") || credentialRule(u.Path) != "" {
		return false
	}
	host := strings.ToLower(u.Host)
	labels := strings.Split(host, ".")
	if len(labels) < 2 || net.ParseIP(host) != nil {
		return false
	}
	for _, s := range labels {
		if !webLabel.MatchString(s) {
			return false
		}
	}
	top := labels[len(labels)-1]
	if len(top) < 2 || top[0] < 'a' || top[0] > 'z' {
		return false
	}
	switch top {
	case "local", "internal", "localhost", "home", "lan", "arpa", "onion", "invalid", "example", "test", "corp":
		return false
	}
	return true
}

// Connect to the exact public IP we checked. The HTTP client's TLS hostname
// remains the original hostname. No system proxy, redirects, credentials,
// cookies, local URLs or page assets are used.
var nonPublicRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

func citationIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.Zone() != "" || addr.Is6() && addr.As16()[0]>>5 != 1 {
		return false
	}
	for _, p := range nonPublicRanges {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}
func dialSource(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(address)
	if e != nil || port != "443" || !publicSource("https://"+host) {
		return nil, errSource
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
	if e != nil || len(ips) == 0 {
		return nil, errSource
	}
	for _, ip := range ips {
		if !citationIP(ip) {
			return nil, errSource
		}
	}
	for i, ip := range ips {
		if i >= 4 {
			break
		}
		d := net.Dialer{Timeout: 3 * time.Second}
		if c, e := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), "443")); e == nil {
			return c, nil
		}
	}
	return nil, errSource
}
func openCitation(ctx context.Context, raw string) (string, error) {
	if !publicSource(raw) {
		return "", errSource
	}
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return "", errSource
	}
	req.Header.Set("Accept", "text/html, text/plain")
	req.Header.Set("Accept-Language", "en, tr;q=0.8")
	tr := &http.Transport{DialContext: dialSource, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10, TLSHandshakeTimeout: 6 * time.Second}
	defer tr.CloseIdleConnections()
	c := http.Client{Timeout: 15 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := c.Do(req)
	if e != nil {
		return "", errSource
	}
	defer resp.Body.Close()
	typ, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || e != nil || (typ != "text/html" && typ != "text/plain") {
		return "", errSource
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if e != nil || len(data) > 2<<20 || !utf8.Valid(data) {
		return "", errSource
	}
	return citationText(data, typ == "text/html")
}

func citationText(data []byte, isHTML bool) (string, error) {
	var b strings.Builder
	if isHTML {
		z := html.NewTokenizer(bytes.NewReader(data))
		hidden := ""
	tokens:
		for {
			switch z.Next() {
			case html.ErrorToken:
				if z.Err() != io.EOF {
					return "", errSource
				}
				break tokens
			case html.StartTagToken:
				name, _ := z.TagName()
				if hidden == "" {
					switch string(name) {
					case "head", "script", "style", "noscript", "template", "svg":
						hidden = string(name)
					}
				}
			case html.EndTagToken:
				name, _ := z.TagName()
				if string(name) == hidden {
					hidden = ""
				}
			case html.TextToken:
				if hidden == "" {
					b.Write(z.Text())
					b.WriteByte(' ')
				}
			}
		}
	} else {
		b.Write(data)
	}
	text := strings.Join(strings.Fields(b.String()), " ")
	if len(text) < 8 {
		return "", errSource
	}
	return text, nil
}
