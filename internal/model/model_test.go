package model

import "testing"

func TestNormalizeAndValidate(t *testing.T) {
	p := &Profile{ID: "pos", Port: 8081, BasePath: "v1/devices", Endpoints: []Endpoint{
		{ID: "e1", Method: "post", Path: "/activate/", Responses: []Response{{ID: "r1", Name: "ok"}}},
	}}
	p.Normalize()
	if p.BasePath != "/v1/devices/" || p.IP != "auto" || p.Scenario.Mode != ScOff || p.Scenario.Percent != 100 {
		t.Fatalf("normalize: %+v", p)
	}
	e := p.Endpoints[0]
	if e.Method != "POST" || e.Path != "activate" || e.ActiveResponse != "r1" || e.Responses[0].Status != 200 || e.Responses[0].Kind != KindHTTP {
		t.Fatalf("endpoint: %+v", e)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if NormalizeBasePath("/") != "/" || NormalizeBasePath("") != "/" {
		t.Fatal("root base path")
	}
}

func TestValidateErrors(t *testing.T) {
	bad := []*Profile{
		{ID: "x", Port: 0},
		{ID: "../x", Port: 80},
		{ID: "x", Port: 80, Endpoints: []Endpoint{{ID: "a", Method: "GET", Path: "p"}, {ID: "b", Method: "GET", Path: "p"}}},
		{ID: "x", Port: 80, Endpoints: []Endpoint{{ID: "a", Method: "TRACE", Path: "p"}}},
		{ID: "x", Port: 80, Endpoints: []Endpoint{{ID: "a", Method: "GET", Path: "p", Responses: []Response{{ID: "r", Kind: "weird"}}}}},
		{ID: "x", Port: 80, Scenario: Scenario{Mode: "nope"}},
	}
	for i, p := range bad {
		p.Normalize()
		if err := p.Validate(); err == nil {
			t.Errorf("case %d: want error", i)
		}
	}
}

func TestDuplicateResponseNamesGetNumbers(t *testing.T) {
	p := &Profile{ID: "x", Port: 80, Endpoints: []Endpoint{{ID: "e", Method: "GET", Path: "s", Responses: []Response{
		{ID: "a", Name: "Error"}, {ID: "b", Name: "Error"}, {ID: "c", Name: "error"}, {ID: "d", Name: ""},
	}}}}
	p.Normalize()
	got := []string{}
	for _, r := range p.Endpoints[0].Responses {
		got = append(got, r.Name)
	}
	want := []string{"Error", "Error 2", "error 3", "Response"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names %v, want %v", got, want)
		}
	}
}
