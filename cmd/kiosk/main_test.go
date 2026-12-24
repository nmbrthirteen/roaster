package main

import "testing"

func TestAtPinsThePath(t *testing.T) {
	cases := []struct{ in, page, want string }{
		{"http://localhost:3000", "/kiosk", "http://localhost:3000/kiosk"},
		{"http://localhost:3000/", "/kiosk", "http://localhost:3000/kiosk"},
		{"http://localhost:3000/preview", "/kiosk", "http://localhost:3000/kiosk"},
		{"http://localhost:3000/kiosk", "/kiosk", "http://localhost:3000/kiosk"},
		{"http://localhost:3000/kiosk?a=1", "/kiosk", "http://localhost:3000/kiosk"},
		{"http://localhost:3000/kiosk", "/preview", "http://localhost:3000/preview"},
		{"https://roast.upgaming.com", "/preview", "https://roast.upgaming.com/preview"},
	}
	for _, c := range cases {
		if got := at(c.in, c.page); got != c.want {
			t.Errorf("at(%q, %q)\n got %q\nwant %q", c.in, c.page, got, c.want)
		}
	}
}

func TestTheWatchedWindowIsNotAskedToWatchAgain(t *testing.T) {
	got := withoutWatch([]string{"-watch", "-config", "roaster.json", "--watch=true"})
	if len(got) != 2 || got[0] != "-config" || got[1] != "roaster.json" {
		t.Errorf("the window must get every flag but -watch, or it would start watching itself, got %v", got)
	}
}

func TestOnlyTheStandsOwnPageMayAskForTheCamera(t *testing.T) {
	const home = "http://localhost:3000/kiosk"
	for asker, want := range map[string]bool{
		"http://localhost:3000/":          true,
		"http://LOCALHOST:3000":           true,
		"https://localhost:3000/":         false,
		"http://localhost:8080/":          false,
		"http://localhost.evil.com:3000/": false,
		"https://portal.venue.example/":   false,
		"about:blank":                     false,
		"":                                false,
	} {
		if got := sameOrigin(asker, home); got != want {
			t.Errorf("sameOrigin(%q) = %v, want %v", asker, got, want)
		}
	}
}
