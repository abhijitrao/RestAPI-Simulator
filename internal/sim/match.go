package sim

import (
	"net/url"
	"strings"

	"github.com/abhijitrao/restapi-simulator/internal/model"
)

// matchResult says what a request path matched.
type matchResult struct {
	Endpoint   *model.Endpoint
	Params     map[string]string
	PathOnly   bool // the path matched an endpoint, but not with this method
	InBasePath bool
}

// match finds the endpoint for a method and URL path under the profile's base path.
// Endpoint paths can hold params like "orders/:id"; exact segments win over params.
func match(p *model.Profile, method, urlPath string) matchResult {
	res := matchResult{}
	base := p.BasePath
	path := urlPath
	if !strings.HasSuffix(path, "/") && path+"/" == base {
		path += "/"
	}
	if !strings.HasPrefix(path, base) {
		return res
	}
	res.InBasePath = true
	rest := strings.Trim(strings.TrimPrefix(path, base), "/")
	reqSegs := splitSegs(rest)

	bestScore := -1
	for i := range p.Endpoints {
		e := &p.Endpoints[i]
		params, score, ok := matchSegs(splitSegs(e.Path), reqSegs)
		if !ok {
			continue
		}
		if e.Method != method {
			res.PathOnly = true
			continue
		}
		if score > bestScore {
			bestScore = score
			res.Endpoint = e
			res.Params = params
		}
	}
	if res.Endpoint != nil {
		res.PathOnly = false
	}
	return res
}

func splitSegs(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "/")
	for i, x := range parts {
		if u, err := url.PathUnescape(x); err == nil {
			parts[i] = u
		}
	}
	return parts
}

// matchSegs returns path params and a score: exact segments count more than params.
func matchSegs(pattern, req []string) (map[string]string, int, bool) {
	if len(pattern) != len(req) {
		return nil, 0, false
	}
	params := map[string]string{}
	score := 0
	for i, seg := range pattern {
		switch {
		case strings.HasPrefix(seg, ":") && len(seg) > 1:
			params[seg[1:]] = req[i]
		case strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") && len(seg) > 2:
			params[seg[1:len(seg)-1]] = req[i]
		case seg == req[i]:
			score += 2
		default:
			return nil, 0, false
		}
	}
	return params, score, true
}
