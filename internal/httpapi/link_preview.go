package httpapi

import (
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

const previewLimit = 1 << 20

// previewLink performs a bounded anonymous read of public page metadata. The
// dialog treats every failure as "unavailable" instead of blocking the editor.
func (a Thought) installLinkPreview(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/thought-workshop/link-preview", handle(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := principal(r, false); err != nil {
			return err
		}
		value := r.URL.Query().Get("url")
		if value == "" || maxRunes(value, 8192) {
			jsonio.Write(w, 200, previewFallback(value, ""))
			return nil
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		jsonio.Write(w, 200, fetchPreview(ctx, value))
		return nil
	}))
}

func maxRunes(value string, limit int) bool { return utf8.RuneCountInString(value) > limit }

func previewFallback(value, domain string) map[string]any {
	return map[string]any{"url": value, "final_url": value, "domain": domain, "title": nil, "description": nil, "available": false}
}

func fetchPreview(ctx context.Context, value string) map[string]any {
	target, err := parsePreviewURL(value)
	if err != nil {
		return previewFallback(value, "")
	}
	result, ok := readPreview(ctx, target)
	if !ok {
		return previewFallback(value, target.Hostname())
	}
	result["url"] = value
	return result
}

func parsePreviewURL(value string) (*url.URL, error) {
	for _, char := range value {
		if char < 32 {
			return nil, errPreview
		}
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil || parsed.Host == "" {
		return nil, errPreview
	}
	parsed.Fragment = ""
	return parsed, nil
}

var errPreview = &previewError{}

type previewError struct{}

func (*previewError) Error() string { return "unsupported preview url" }

func previewPort(target *url.URL) string {
	if port := target.Port(); port != "" {
		return port
	}
	if target.Scheme == "https" {
		return "443"
	}
	return "80"
}

func readPreview(ctx context.Context, target *url.URL) (map[string]any, bool) {
	current := target
	for hop := 0; hop < 4; hop++ {
		address, err := publicAddress(ctx, current)
		if err != nil {
			return nil, false
		}
		response, err := previewRequest(ctx, current, address)
		if err != nil {
			return nil, false
		}
		if response.StatusCode >= 300 && response.StatusCode < 400 && response.StatusCode != 304 {
			location := response.Header.Get("Location")
			response.Body.Close()
			if location == "" || hop == 3 {
				return nil, false
			}
			next, err := url.Parse(location)
			if err != nil {
				return nil, false
			}
			target, err := parsePreviewURL(current.ResolveReference(next).String())
			if err != nil {
				return nil, false
			}
			current = target
			continue
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, false
		}
		mime := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
		if mime != "text/html" && mime != "application/xhtml+xml" {
			return nil, false
		}
		body, ok := readPreviewBody(response)
		if !ok {
			return nil, false
		}
		title, description := previewMetadata(body)
		return map[string]any{
			"final_url":   current.String(),
			"domain":      current.Hostname(),
			"title":       title,
			"description": description,
			"available":   title != nil || description != nil,
		}, true
	}
	return nil, false
}

// publicAddress resolves the destination and refuses anything that is not a
// globally routable unicast address, including private, loopback and multicast.
func publicAddress(ctx context.Context, target *url.URL) (string, error) {
	host := target.Hostname()
	port := previewPort(target)
	lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addresses, err := net.DefaultResolver.LookupIPAddr(lookup, host)
	if err != nil || len(addresses) == 0 {
		return "", errPreview
	}
	values := make([]string, 0, len(addresses))
	for _, address := range addresses {
		ip := address.IP
		if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
			return "", errPreview
		}
		values = append(values, ip.String())
	}
	sort.Strings(values)
	return net.JoinHostPort(values[0], port), nil
}

func previewRequest(ctx context.Context, target *url.URL, address string) (*http.Response, error) {
	serverName := ""
	if net.ParseIP(target.Hostname()) == nil {
		serverName = target.Hostname()
	}
	transport := &http.Transport{
		Proxy:             nil,
		ForceAttemptHTTP2: false,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			dialer := net.Dialer{Timeout: 3 * time.Second}
			return dialer.DialContext(ctx, "tcp", address)
		},
		TLSClientConfig:   &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, "GET", target.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Host = target.Host
	request.Header.Set("Accept", "text/html,application/xhtml+xml")
	request.Header.Set("Accept-Encoding", "gzip, deflate")
	request.Header.Set("User-Agent", "FuturePropsLab-LinkPreview/1.0")
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client.Do(request)
}

func readPreviewBody(response *http.Response) (string, bool) {
	var source io.Reader = io.LimitReader(response.Body, previewLimit+1)
	var decoder io.Reader
	switch strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding"))) {
	case "", "identity":
		decoder = source
	case "gzip":
		reader, err := gzip.NewReader(source)
		if err != nil {
			return "", false
		}
		defer reader.Close()
		decoder = reader
	case "deflate":
		reader, err := zlib.NewReader(source)
		if err != nil {
			return "", false
		}
		defer reader.Close()
		decoder = reader
	default:
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(decoder, previewLimit+1))
	if err != nil || len(data) > previewLimit {
		return "", false
	}
	return string(data), true
}

func previewMetadata(body string) (*string, *string) {
	meta := map[string]string{}
	for index := 0; index < len(body); {
		lower := strings.ToLower(body[index:])
		if !strings.HasPrefix(lower, "<meta") {
			next := strings.IndexByte(body[index:], '<')
			if next < 0 {
				break
			}
			if next == 0 {
				index++
			} else {
				index += next
			}
			continue
		}
		end := attributeEnd(body, index)
		if end < 0 {
			break
		}
		attributes := htmlAttributes(body[index : end+1])
		name := strings.ToLower(strings.TrimSpace(attributes["property"]))
		if name == "" {
			name = strings.ToLower(strings.TrimSpace(attributes["name"]))
		}
		content := attributes["content"]
		if content != "" && (name == "og:title" || name == "og:description" || name == "description") {
			if _, exists := meta[name]; !exists {
				meta[name] = content
			}
		}
		index = end + 1
	}
	title := cleanPreviewText(meta["og:title"], 240)
	if title == nil {
		title = cleanPreviewText(documentTitle(body), 240)
	}
	description := cleanPreviewText(meta["og:description"], 600)
	if description == nil {
		description = cleanPreviewText(meta["description"], 600)
	}
	return title, description
}

func attributeEnd(body string, start int) int {
	quote := byte(0)
	for index := start; index < len(body); index++ {
		char := body[index]
		if quote != 0 {
			if char == quote {
				quote = 0
			}
			continue
		}
		switch char {
		case '"', '\'':
			quote = char
		case '>':
			return index
		}
	}
	return -1
}

func htmlAttributes(tag string) map[string]string {
	result := map[string]string{}
	index := strings.IndexByte(tag, ' ')
	if index < 0 {
		return result
	}
	for index < len(tag) {
		for index < len(tag) && (tag[index] == ' ' || tag[index] == '\t' || tag[index] == '\n' || tag[index] == '\r' || tag[index] == '/') {
			index++
		}
		start := index
		for index < len(tag) && isAttributeName(tag[index]) {
			index++
		}
		if start == index {
			index++
			continue
		}
		name := strings.ToLower(tag[start:index])
		for index < len(tag) && (tag[index] == ' ' || tag[index] == '\t' || tag[index] == '\n' || tag[index] == '\r') {
			index++
		}
		if index >= len(tag) || tag[index] != '=' {
			continue
		}
		index++
		for index < len(tag) && (tag[index] == ' ' || tag[index] == '\t' || tag[index] == '\n' || tag[index] == '\r') {
			index++
		}
		var value string
		if index < len(tag) && (tag[index] == '"' || tag[index] == '\'') {
			quote := tag[index]
			index++
			valueStart := index
			for index < len(tag) && tag[index] != quote {
				index++
			}
			value = tag[valueStart:index]
			if index < len(tag) {
				index++
			}
		} else {
			valueStart := index
			for index < len(tag) && tag[index] != ' ' && tag[index] != '>' && tag[index] != '/' {
				index++
			}
			value = tag[valueStart:index]
		}
		if _, exists := result[name]; !exists {
			result[name] = html.UnescapeString(value)
		}
	}
	return result
}

func isAttributeName(char byte) bool {
	return char == ':' || char == '-' || char == '_' || (char >= '0' && char <= '9') || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z')
}

func documentTitle(body string) string {
	lower := strings.ToLower(body)
	start := strings.Index(lower, "<title")
	if start < 0 {
		return ""
	}
	open := strings.IndexByte(lower[start:], '>')
	if open < 0 {
		return ""
	}
	open += start
	closeAt := strings.Index(lower[open:], "</title>")
	if closeAt < 0 {
		return ""
	}
	return html.UnescapeString(body[open+1 : open+closeAt])
}

func cleanPreviewText(value string, limit int) *string {
	cleaned := strings.Join(strings.Fields(value), " ")
	if cleaned == "" {
		return nil
	}
	runes := []rune(cleaned)
	if len(runes) > limit {
		runes = runes[:limit]
	}
	out := string(runes)
	return &out
}
