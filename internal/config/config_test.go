package config

import "testing"

func validApp() AppSpec {
	return AppSpec{ID: "a1", Name: "test", Kind: KindTCP, Local: "127.0.0.1:8080", RemotePort: 10000}
}

func TestValidateTCP(t *testing.T) {
	a := validApp()
	if err := a.Validate(); err != nil {
		t.Fatalf("valid app rejected: %v", err)
	}
	a.RemotePort = 70000
	if err := a.Validate(); err == nil {
		t.Fatal("port 70000 accepted")
	}
	a = validApp()
	a.Local = "no-port"
	if err := a.Validate(); err == nil {
		t.Fatal("local without port accepted")
	}
	a = validApp()
	a.Kind = "gopher"
	if err := a.Validate(); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestValidateHTTP(t *testing.T) {
	a := validApp()
	a.Kind = KindHTTP
	a.RemotePort = 0
	a.SubDomain = "diary"
	if err := a.Validate(); err != nil {
		t.Fatalf("subdomain http rejected: %v", err)
	}
	a.SubDomain = ""
	a.Domains = []string{"Blog.Example.com."}
	if err := a.Validate(); err != nil {
		t.Fatalf("custom domain rejected: %v", err)
	}
	a.Domains = []string{"not a domain"}
	if err := a.Validate(); err == nil {
		t.Fatal("invalid domain accepted")
	}
	a.Domains = nil
	a.SubDomain = ""
	if err := a.Validate(); err == nil {
		t.Fatal("http without any domain accepted")
	}
}

func TestHTTPDomainRulesMatchDeviceDocument(t *testing.T) {
	for _, tc := range []struct {
		domain string
		valid  bool
	}{
		{"localhost", false},
		{"LoCalHost.", false},
		{"App.Localhost.", true},
		{"blog.example.com..", false},
		{"bad domain", false},
	} {
		a := validApp()
		a.Kind = KindHTTP
		a.Domains = []string{"site.example.com", tc.domain}
		doc := Document{Apps: []AppSpec{a}}
		if (a.Validate() == nil) != tc.valid || (doc.Validate() == nil) != tc.valid {
			t.Errorf("wrong domain policy for %q", tc.domain)
		}
	}
}

func TestValidateSTCP(t *testing.T) {
	a := validApp()
	a.Kind = KindSTCP
	a.RemotePort = 0
	a.Secret = "short"
	if err := a.Validate(); err == nil {
		t.Fatal("short stcp secret accepted")
	}
	a.Secret = "a-sufficiently-long-secret"
	if err := a.Validate(); err != nil {
		t.Fatalf("valid stcp rejected: %v", err)
	}
}

func TestValidateVisitor(t *testing.T) {
	d := &Document{Visitors: []VisitorSpec{{
		ID: "v1", TargetDeviceID: "dev-abc", TargetAppID: "a1",
		Secret: "a-sufficiently-long-secret", LocalPort: 1445,
	}}}
	if err := d.Validate(); err != nil {
		t.Fatalf("valid visitor rejected: %v", err)
	}
	d.Visitors[0].LocalPort = 0
	if err := d.Validate(); err == nil {
		t.Fatal("visitor with port 0 accepted")
	}
}

func TestDocumentDuplicateIDs(t *testing.T) {
	a := validApp()
	d := &Document{Apps: []AppSpec{a, a}}
	if err := d.Validate(); err == nil {
		t.Fatal("duplicate app ids accepted")
	}
}

func TestMarshalRoundTrip(t *testing.T) {
	d := &Document{Apps: []AppSpec{validApp()}}
	raw, err := MarshalDocument(d)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnmarshalDocument(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Apps[0].Local != d.Apps[0].Local || got.Apps[0].Kind != d.Apps[0].Kind {
		t.Fatalf("roundtrip mismatch: %+v", got.Apps[0])
	}
}
