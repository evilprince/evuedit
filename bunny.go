package main

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type bunnyConfig struct {
	storageZone string
	password    string
	endpoint    *url.URL
	cdnBase     *url.URL
	storagePath string
}

func bunnyConfigFromEnv() (*bunnyConfig, error) {
	zone := strings.TrimSpace(os.Getenv("EVUEDIT_BUNNY_STORAGE_ZONE"))
	password := strings.TrimSpace(os.Getenv("EVUEDIT_BUNNY_STORAGE_PASSWORD"))
	endpointRaw := strings.TrimSpace(os.Getenv("EVUEDIT_BUNNY_STORAGE_ENDPOINT"))
	cdnRaw := strings.TrimSpace(os.Getenv("EVUEDIT_BUNNY_CDN_BASE_URL"))
	storagePath := strings.Trim(strings.TrimSpace(os.Getenv("EVUEDIT_BUNNY_STORAGE_PATH")), "/")
	provided := zone != "" || password != "" || endpointRaw != "" || cdnRaw != ""
	if !provided {
		return nil, nil
	}
	if zone == "" || password == "" || endpointRaw == "" || cdnRaw == "" {
		return nil, fmt.Errorf("Bunny publishing requires EVUEDIT_BUNNY_STORAGE_ZONE, EVUEDIT_BUNNY_STORAGE_PASSWORD, EVUEDIT_BUNNY_STORAGE_ENDPOINT, and EVUEDIT_BUNNY_CDN_BASE_URL")
	}
	endpoint, err := parseBunnyBaseURL(endpointRaw, "EVUEDIT_BUNNY_STORAGE_ENDPOINT")
	if err != nil {
		return nil, err
	}
	cdn, err := parseBunnyBaseURL(cdnRaw, "EVUEDIT_BUNNY_CDN_BASE_URL")
	if err != nil {
		return nil, err
	}
	if storagePath == "" {
		storagePath = "evuedit"
	}
	return &bunnyConfig{storageZone: zone, password: password, endpoint: endpoint, cdnBase: cdn, storagePath: storagePath}, nil
}

func parseBunnyBaseURL(raw, name string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%s must be an HTTPS base URL without credentials, query, or fragment", name)
	}
	return u, nil
}

func uploadJobImages(ctx context.Context, config *bunnyConfig, outputDir, jobID string, files []string) (map[string]string, error) {
	client := &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return uploadJobImagesWithClient(ctx, client, config, outputDir, jobID, files)
}

func uploadJobImagesWithClient(ctx context.Context, client *http.Client, config *bunnyConfig, outputDir, jobID string, files []string) (map[string]string, error) {
	urls := make(map[string]string)
	for _, name := range files {
		ext := strings.ToLower(filepath.Ext(name))
		contentType := bunnyImageContentType(ext)
		if !strings.HasPrefix(contentType, "image/") {
			continue
		}
		file, err := os.Open(filepath.Join(outputDir, name))
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", name, err)
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("stat %s: %w", name, err)
		}
		objectPath := strings.Trim(config.storagePath, "/") + "/" + jobID + "/" + name
		storageURL := bunnyObjectURL(config.endpoint, config.storageZone, objectPath)
		request, err := http.NewRequestWithContext(ctx, http.MethodPut, storageURL, file)
		if err != nil {
			file.Close()
			return nil, err
		}
		request.ContentLength = info.Size()
		request.Header.Set("AccessKey", config.password)
		request.Header.Set("Content-Type", contentType)
		response, err := client.Do(request)
		file.Close()
		if err != nil {
			return nil, fmt.Errorf("upload %s: %w", name, err)
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			body, _ := io.ReadAll(io.LimitReader(response.Body, 2049))
			response.Body.Close()
			message := strings.TrimSpace(string(body))
			if len(message) > 2048 {
				message = message[:2048] + "…"
			}
			if message == "" {
				return nil, fmt.Errorf("upload %s returned Bunny HTTP %s with an empty response body", name, response.Status)
			}
			return nil, fmt.Errorf("upload %s returned Bunny HTTP %s: %s", name, response.Status, message)
		}
		response.Body.Close()
		urls[name] = bunnyPublicURL(config.cdnBase, objectPath)
	}
	return urls, nil
}

func bunnyObjectURL(base *url.URL, zone, objectPath string) string {
	segments := []string{strings.Trim(base.Path, "/"), zone, objectPath}
	return appendEscapedBunnyPath(base, segments...)
}

func bunnyPublicURL(base *url.URL, objectPath string) string {
	return appendEscapedBunnyPath(base, strings.Trim(base.Path, "/"), objectPath)
}

func appendEscapedBunnyPath(base *url.URL, segments ...string) string {
	parts := make([]string, 0, len(segments)*2)
	for _, segment := range segments {
		for _, part := range strings.Split(strings.Trim(segment, "/"), "/") {
			if part != "" {
				parts = append(parts, part)
			}
		}
	}
	u := *base
	u.Path = "/" + strings.Join(parts, "/")
	u.RawPath = ""
	return u.String()
}

func bunnyImageContentType(ext string) string {
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return mime.TypeByExtension(ext)
	}
}
