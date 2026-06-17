package httpapi

import (
	"net/http"
	"net/url"
)

type requestOrigin struct {
	scheme string
	host   string
}

func requireSameOrigin(next http.Handler) http.Handler {
	return requireSameOriginWithPublicURL(next, "")
}

func requireSameOriginWithPublicURL(next http.Handler, publicURL string) http.Handler {
	publicOrigin, hasPublicOrigin := parsePublicOrigin(publicURL)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isStateChangingMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		allowedOrigins := []requestOrigin{{scheme: requestScheme(r), host: r.Host}}
		if hasPublicOrigin {
			allowedOrigins = append(allowedOrigins, publicOrigin)
		}

		origin := r.Header.Get("Origin")
		if origin != "" {
			if sameOriginHeader(origin, allowedOrigins) {
				next.ServeHTTP(w, r)
				return
			}

			w.WriteHeader(http.StatusForbidden)
			return
		}

		if sameOriginHeader(r.Header.Get("Referer"), allowedOrigins) {
			next.ServeHTTP(w, r)
			return
		}

		w.WriteHeader(http.StatusForbidden)
	})
}

func isStateChangingMethod(method string) bool {
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete
}

func parsePublicOrigin(publicURL string) (requestOrigin, bool) {
	parsed, err := url.Parse(publicURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return requestOrigin{}, false
	}

	return requestOrigin{scheme: parsed.Scheme, host: parsed.Host}, true
}

func sameOriginHeader(value string, allowedOrigins []requestOrigin) bool {
	if value == "" {
		return false
	}
	originURL, err := url.Parse(value)
	if err != nil || originURL.Scheme == "" || originURL.Host == "" {
		return false
	}
	for _, allowed := range allowedOrigins {
		if originURL.Scheme == allowed.scheme && originURL.Host == allowed.host {
			return true
		}
	}
	return false
}

func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}
