package mistral

import "net/http"

var allowedClientHeaders = map[string]struct{}{
	"content-type":       {},
	"accept":             {},
	"x-affinity":         {},
	"x-session-id":       {},
	"x-session-affinity": {},
}

type HeaderOptions struct {
	Key       string
	Stream    bool
	UserAgent string
}

func SanitizeHeaders(incoming http.Header, options HeaderOptions) http.Header {
	headers := make(http.Header)
	for name, values := range incoming {
		lower := headerName(name)
		if _, allowed := allowedClientHeaders[lower]; !allowed {
			continue
		}
		for _, value := range values {
			headers.Add(lower, value)
		}
	}

	if options.Stream {
		headers.Set("Accept", "text/event-stream")
	} else if accept := headers.Get("Accept"); accept == "" || accept == "*/*" {
		headers.Set("Accept", "application/json")
	}
	if headers.Get("Content-Type") == "" {
		headers.Set("Content-Type", "application/json")
	}
	if options.Key != "" {
		headers.Set("Authorization", "Bearer "+options.Key)
	}
	if options.UserAgent != "" {
		headers.Set("User-Agent", options.UserAgent)
	}
	return headers
}

func headerName(name string) string {
	lower := make([]byte, len(name))
	for index := 0; index < len(name); index++ {
		character := name[index]
		if character >= 'A' && character <= 'Z' {
			character += 'a' - 'A'
		}
		lower[index] = character
	}
	return string(lower)
}
