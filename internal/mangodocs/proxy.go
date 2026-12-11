package mangodocs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var engineBuild = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-.][0-9a-fA-F]+)*$`)

// enginePath deliberately excludes command/converter/admin/example endpoints.
func enginePath(p, key string) bool {
	if strings.Contains(p, "..") || strings.Contains(p, "\\") || strings.Contains(strings.ToLower(p), "%2f") {
		return false
	}
	// ONLYOFFICE 10 loads these fixed public asset catalogs from the build root.
	// Do not generalize this to JSON endpoints: command/admin APIs stay excluded.
	if p == "plugins.json" || p == "themes.json" {
		return true
	}
	for _, prefix := range []string{"web-apps/", "sdkjs/", "sdkjs-plugins/", "fonts/", "dictionaries/"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	// Versioned engine assets have a build-number prefix; only permit the same
	// explicit routes after stripping that prefix, never arbitrary engine paths.
	head, tail, found := strings.Cut(p, "/")
	if found && engineBuild.MatchString(head) {
		return enginePath(tail, key)
	}
	return strings.HasPrefix(p, "doc/"+key+"/") || validCachePath("/"+p, key)
}
func (s *Service) proxy(w http.ResponseWriter, r *http.Request) {
	identity := s.Identity
	publicOrigin := s.PublicURL
	if s.EnginePublicURL != "" {
		identity = s.engineIdentity
		publicOrigin = s.EnginePublicURL
	}
	u, ok := identity(r)
	if !ok {
		http.Error(w, "Editor authorization required", 401)
		return
	}
	sid := r.PathValue("session")
	g, _, e := s.access(r.Context(), u.ID, sid)
	if e != nil {
		http.Error(w, "Access revoked", 403)
		return
	}
	rest := r.PathValue("rest")
	if !enginePath(rest, g.Key) {
		http.Error(w, "Engine route not permitted", 403)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		expected, err := url.Parse(publicOrigin)
		given, err2 := url.Parse(origin)
		if err != nil || err2 != nil || given.Host != expected.Host || given.Scheme != expected.Scheme {
			http.Error(w, "Forbidden origin", 403)
			return
		}
	}
	target, e := url.Parse(s.InternalURL)
	if e != nil {
		http.Error(w, "Unavailable", 503)
		return
	}
	prefix := "/docs/engine/" + sid
	public, _ := url.Parse(publicOrigin)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Director = func(out *http.Request) {
		out.URL.Scheme = target.Scheme
		out.URL.Host = target.Host
		out.URL.Path = "/" + rest
		out.URL.RawPath = ""
		out.Host = target.Host
		out.Header.Del("Cookie")
		out.Header.Del("Authorization")
		out.Header.Del("Forwarded")
		out.Header.Set("X-Forwarded-Host", public.Host+prefix)
		out.Header.Set("X-Forwarded-Proto", public.Scheme)
		// ONLYOFFICE's nginx redirects concatenate forwarded host and prefix.
		// Its Node service already receives the virtual path in forwarded host;
		// sending it twice makes cache redirects escape this session's route.
		out.Header.Del("X-Forwarded-Prefix")
	}
	proxy.ModifyResponse = func(resp *http.Response) error {
		resp.Header.Del("Set-Cookie")
		if s.EnginePublicURL != "" {
			resp.Header.Del("X-Frame-Options")
			resp.Header.Set("Content-Security-Policy", "frame-ancestors "+s.PublicURL+" "+s.EnginePublicURL+"; base-uri 'self'")
			resp.Header.Set("Referrer-Policy", "no-referrer")
		}
		resp.Header.Set("Cache-Control", "no-store")
		if location := resp.Header.Get("Location"); location != "" {
			loc, err := url.Parse(location)
			if err != nil {
				return err
			}
			if loc.IsAbs() && loc.Host != target.Host && loc.Host != public.Host {
				return errors.New("unexpected engine redirect")
			}
			if strings.HasPrefix(loc.Path, "/") && !strings.HasPrefix(loc.Path, prefix+"/") {
				loc.Scheme = ""
				loc.Host = ""
				loc.Path = prefix + loc.Path
				resp.Header.Set("Location", loc.String())
			}
		}
		if resp.StatusCode == http.StatusSwitchingProtocols {
			body := resp.Body
			// Closing the upstream upgraded stream also terminates ReverseProxy's
			// downstream copy loop. Recheck the actual login, not a cached user object.
			go func() {
				ticker := time.NewTicker(10 * time.Second)
				defer ticker.Stop()
				deadline := time.NewTimer(2 * time.Hour)
				defer deadline.Stop()
				for {
					select {
					case <-deadline.C:
						body.Close()
						return
					case <-r.Context().Done():
						body.Close()
						return
					case <-ticker.C:
						ctx, c := context.WithTimeout(context.Background(), 4*time.Second)
						check := r.Clone(ctx)
						who, valid := identity(check)
						if valid && who.ID == u.ID {
							_, _, accessErr := s.access(ctx, u.ID, sid)
							valid = accessErr == nil
						} else {
							valid = false
						}
						c()
						if !valid {
							body.Close()
							return
						}
					}
				}
			}()
		}
		return nil
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, e error) {
		http.Error(w, "Document engine unavailable", 502)
	}
	proxy.ServeHTTP(w, r)
}
