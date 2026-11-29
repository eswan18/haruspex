package rules

// SafeReturnPath reduces a post-login return URL to a path on this site.
// Ported from lib/safe-return-path.ts.
//
// The return URL comes from a query parameter, so it is attacker-controlled:
// a link to /login?redirect=https://evil.example must not send a freshly
// signed-in reader off-site. Anything that does not resolve to baseURL's
// origin (scheme, host and port) becomes "/"; so does an empty value and
// anything that cannot be parsed.
//
// The URL is resolved the way a browser resolves it (see whatwgurl.go), not
// the way net/url does, because browsers treat "//host", "/\host" and
// "/<tab>/host" as other sites. The result is the browser-normalised
// path + query + fragment, and it is checked a second time: "/.//evil.example"
// is same-origin when first resolved, but its path is "//evil.example", which
// is another site once the result is used.
//
// Three differences from the original, all towards "/". A baseURL that is
// not http or https always gives "/". A return URL whose host is not plain
// ASCII gives "/" even if a browser would have mapped it onto this site's
// host. And "blob:<a URL on this site>" gives "/", where the original, which
// took a blob URL's origin from the URL inside it, returned that inner URL
// whole. On 400,000 generated inputs checked against the original running on
// Node there was no other difference.
func SafeReturnPath(returnURL, baseURL string) string {
	if returnURL == "" {
		return "/"
	}
	base, ok := parseWHATWGURL(baseURL, nil)
	if !ok || base.opaque {
		return "/"
	}
	target, ok := parseWHATWGURL(returnURL, base)
	if !ok || !target.sameOrigin(base) {
		return "/"
	}
	path := target.pathname() + target.search() + target.hash()
	again, ok := parseWHATWGURL(path, base)
	if !ok || !again.sameOrigin(base) {
		return "/"
	}
	return path
}
