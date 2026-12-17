package sim

import (
	"testing"

	"github.com/abhijitrao/restapi-simulator/internal/model"
)

func TestMatch(t *testing.T) {
	p := &model.Profile{BasePath: "/v1/devices/", Endpoints: []model.Endpoint{
		{ID: "a", Method: "POST", Path: "activate"},
		{ID: "b", Method: "GET", Path: "orders/:id"},
		{ID: "c", Method: "GET", Path: "orders/latest"},
		{ID: "d", Method: "GET", Path: "items/{sku}/stock"},
		{ID: "root", Method: "GET", Path: ""},
	}}
	cases := []struct {
		method, path, want string
		param, val         string
		pathOnly           bool
	}{
		{"POST", "/v1/devices/activate", "a", "", "", false},
		{"POST", "/v1/devices/activate/", "a", "", "", false},
		{"GET", "/v1/devices/activate", "", "", "", true},
		{"GET", "/v1/devices/orders/7", "b", "id", "7", false},
		{"GET", "/v1/devices/orders/latest", "c", "", "", false},
		{"GET", "/v1/devices/items/AB%201/stock", "d", "sku", "AB 1", false},
		{"GET", "/v1/devices/", "root", "", "", false},
		{"GET", "/v1/devices", "root", "", "", false},
		{"GET", "/v2/devices/activate", "", "", "", false},
		{"GET", "/v1/devices/orders/7/x", "", "", "", false},
	}
	for _, c := range cases {
		m := match(p, c.method, c.path)
		got := ""
		if m.Endpoint != nil {
			got = m.Endpoint.ID
		}
		if got != c.want || m.PathOnly != c.pathOnly {
			t.Errorf("%s %s: got %q pathOnly=%v, want %q pathOnly=%v", c.method, c.path, got, m.PathOnly, c.want, c.pathOnly)
		}
		if c.param != "" && m.Params[c.param] != c.val {
			t.Errorf("%s %s: param %s=%q, want %q", c.method, c.path, c.param, m.Params[c.param], c.val)
		}
	}
}
