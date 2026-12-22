package relayurl

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	// Timeout borne une résolution entière, redirections comprises.
	Timeout      = 10 * time.Second
	maxRedirects = 3
	// userAgent ne dit rien de la machine ni de la version.
	userAgent = "teskatl"
)

// Resolver lit les documents. Sa valeur zéro convient.
type Resolver struct {
	// Roots remplace les autorités du système (tests).
	Roots *x509.CertPool
	// Timeout remplace Timeout (tests).
	Timeout time.Duration
}

// Fetch lit le document d'un site, sous sa forme rendue par Parse.
//
// Une redirection vers un autre hôte est suivie : le site authentifié la
// sert lui-même, il délègue comme il pourrait publier d'autres adresses
// (example.org vers www.example.org). Chaque hôte traversé présente un
// certificat valable pour son nom, et ServedBy dit lequel a répondu.
func (r *Resolver) Fetch(ctx context.Context, site string) (Document, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u, err := url.Parse(documentURL(site))
	if err != nil {
		return Document{}, errorf(CodeBadAddress, "%w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Document{}, errorf(CodeBadAddress, "%w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:                  http.ProxyFromEnvironment,
			TLSClientConfig:        &tls.Config{RootCAs: r.Roots, MinVersion: tls.VersionTLS12},
			ForceAttemptHTTP2:      true,
			DisableKeepAlives:      true,
			DisableCompression:     true,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			req.Header.Del("Referer")
			switch {
			case req.URL.Scheme != "https":
				return errorf(CodeNoDocument, "%s redirige vers une adresse sans TLS", u.Host)
			case len(via) > maxRedirects:
				return errorf(CodeNoDocument, "%s redirige plus de %d fois", u.Host, maxRedirects)
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return Document{}, requestError(u.Host, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return Document{}, errorf(CodeNoAnswer, "%s est en panne ou surchargé (HTTP %d)", u.Host, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return Document{}, errorf(CodeNoDocument, "pas de document de relais à %s (HTTP %d)", u, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDocument+1))
	if err != nil {
		return Document{}, requestError(u.Host, err)
	}
	if len(b) > maxDocument {
		return Document{}, errorf(CodeInvalidDocument, "document de plus de %d Kio", maxDocument>>10)
	}
	final := resp.Request.URL
	d, err := parseDocument(b, isLoopback(u.Hostname()) && isLoopback(final.Hostname()))
	if err == nil && final.Host != u.Host {
		d.servedBy = final.String()
	}
	return d, err
}
