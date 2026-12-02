package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const maxThumbAssetBytes = 8 << 20

var unsafeThumbSVG = regexp.MustCompile(`(?i)(<!\s*doctype|<!\s*entity|<\s*script\b|<\s*foreignobject\b|\bhref\s*=|url\s*\(|@import|<\s*animate\b|<\s*set\b)`)

func validateThumbAssetURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("must be an HTTPS URL without embedded credentials")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !isPublicThumbIP(ip) {
		return fmt.Errorf("URL host must be a public IP address")
	}
	return nil
}

func isPublicThumbIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsMulticast() && !ip.IsUnspecified()
}

func publicThumbIPs(ctx context.Context, host string) ([]net.IPAddr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPublicThumbIP(ip) {
			return nil, fmt.Errorf("asset host resolves to a non-public address")
		}
		return []net.IPAddr{{IP: net.IP(ip.AsSlice())}}, nil
	}
	answers, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve asset host: %w", err)
	}
	if len(answers) == 0 {
		return nil, fmt.Errorf("asset host has no addresses")
	}
	for _, answer := range answers {
		ip, ok := netip.AddrFromSlice(answer.IP)
		if !ok || !isPublicThumbIP(ip) {
			return nil, fmt.Errorf("asset host resolves to a non-public address")
		}
	}
	return answers, nil
}

func thumbAssetHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 10 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := publicThumbIPs(ctx, host)
		if err != nil {
			return nil, err
		}
		var last error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
	return &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return fmt.Errorf("too many redirects")
		}
		return validateThumbAssetURL(req.URL.String())
	}}
}

func downloadThumbAsset(ctx context.Context, rawURL, dest string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if err := validateThumbAssetURL(rawURL); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := thumbAssetHTTPClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch asset: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("fetch asset returned HTTP %s", resp.Status)
	}
	if resp.ContentLength > maxThumbAssetBytes {
		return "", fmt.Errorf("asset exceeds %d-byte download limit", maxThumbAssetBytes)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxThumbAssetBytes+1))
	if err != nil {
		return "", fmt.Errorf("read asset: %w", err)
	}
	if len(data) == 0 || len(data) > maxThumbAssetBytes {
		return "", fmt.Errorf("asset is empty or exceeds %d-byte download limit", maxThumbAssetBytes)
	}
	kind := detectThumbAssetKind(data)
	if kind == "" {
		return "", fmt.Errorf("asset must be PNG, JPEG, WebP, or SVG")
	}
	if kind == "svg" {
		if unsafeThumbSVG.Match(data) {
			return "", fmt.Errorf("SVG asset contains unsupported active or external content")
		}
	}
	path := filepath.Join(dest, fmt.Sprintf("remote-asset-%s.%s", filepath.Base(dest), kind))
	if err := os.WriteFile(path, data, 0600); err != nil {
		return "", err
	}
	return path, nil
}

func detectThumbAssetKind(data []byte) string {
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return "png"
	}
	if len(data) >= 3 && string(data[:3]) == "\xff\xd8\xff" {
		return "jpg"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "webp"
	}
	probe := strings.TrimSpace(strings.TrimPrefix(string(data[:minInt(len(data), 1024)]), "\ufeff"))
	if strings.HasPrefix(probe, "<") && strings.Contains(strings.ToLower(probe), "<svg") {
		return "svg"
	}
	return ""
}

func compositeThumbAssets(ctx context.Context, magick, base string, canvas thumbCanvas, assets []thumbContentAsset, tempDir string) (string, error) {
	if len(assets) == 0 {
		return base, nil
	}
	ordered := append([]thumbContentAsset(nil), assets...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].ZIndex < ordered[j].ZIndex })
	current := base
	for i, asset := range ordered {
		downloaded, err := downloadThumbAsset(ctx, asset.Src, tempDir)
		if err != nil {
			return "", fmt.Errorf("download %s asset %d: %w", asset.Type, i+1, err)
		}
		w, h := maxInt(1, int(float64(canvas.Width)*asset.Size.Width)), maxInt(1, int(float64(canvas.Height)*asset.Size.Height))
		x, y := int(float64(canvas.Width)*asset.Position.X), int(float64(canvas.Height)*asset.Position.Y)
		prepared := filepath.Join(tempDir, fmt.Sprintf("asset-%02d.png", i))
		fit := asset.Fit
		if fit == "" {
			fit = "contain"
		}
		resize := fmt.Sprintf("%dx%d", w, h)
		if fit == "cover" {
			resize += "^"
		}
		prepArgs := []string{"-background", "none", downloaded, "-auto-orient", "-resize", resize, "-gravity", "Center", "-extent", fmt.Sprintf("%dx%d", w, h)}
		opacity := 1.0
		if asset.Opacity != nil {
			opacity = *asset.Opacity
		}
		if opacity < 1 {
			prepArgs = append(prepArgs, "-alpha", "on", "-channel", "A", "-evaluate", "multiply", fmt.Sprintf("%.4f", opacity), "+channel")
		}
		prepArgs = append(prepArgs, prepared)
		if err := runThumbCommand(ctx, magick, prepArgs...); err != nil {
			return "", fmt.Errorf("prepare asset %d: %w", i+1, err)
		}
		next := filepath.Join(tempDir, fmt.Sprintf("composed-%02d.jpg", i))
		if err := runThumbCommand(ctx, magick, current, prepared, "-gravity", "NorthWest", "-geometry", fmt.Sprintf("+%d+%d", x, y), "-compose", "over", "-composite", next); err != nil {
			return "", fmt.Errorf("place asset %d: %w", i+1, err)
		}
		current = next
	}
	return current, nil
}
