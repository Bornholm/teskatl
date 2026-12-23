package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

func newPairWeb(t *testing.T) *pairWeb {
	t.Helper()
	w, err := startPairWeb(proto.PairOffer{Machine: "<poste>", Code: "482-abeille-acier-aigle", Invite: "teskatl1:oWJpZA", Expires: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.srv.Close() })
	return w
}

func browser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, Timeout: 5 * time.Second}
}

func get(t *testing.T, c *http.Client, url string) (int, string) {
	t.Helper()
	r, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return r.StatusCode, string(b)
}

// La page va au premier navigateur, avec son image, et à lui seul.
func TestPairWebFirstBrowserOnly(t *testing.T) {
	w := newPairWeb(t)
	mine, other := browser(t), browser(t)
	// Sans avoir ouvert la page, ni image ni état.
	if code, _ := get(t, other, w.URL+"qr.png"); code != http.StatusForbidden {
		t.Fatalf("image sans la page : %d", code)
	}
	code, page := get(t, mine, w.URL)
	if code != http.StatusOK || !strings.Contains(page, "482-abeille-acier-aigle") || !strings.Contains(page, "&lt;poste&gt;") {
		t.Fatalf("page : %d %s", code, page)
	}
	code, img := get(t, mine, w.URL+"qr.png")
	if _, err := png.Decode(bytes.NewReader([]byte(img))); code != http.StatusOK || err != nil {
		t.Fatalf("image : %d %v", code, err)
	}
	if code, _ := get(t, mine, w.URL); code != http.StatusOK {
		t.Fatalf("page rechargée : %d", code)
	}
	for _, p := range []string{"", "qr.png", "state"} {
		if code, body := get(t, other, w.URL+p); code != http.StatusForbidden || strings.Contains(body, "abeille") {
			t.Errorf("autre navigateur, %q : %d", p, code)
		}
	}
	root := w.URL[:strings.Index(w.URL, w.path)]
	if code, _ := get(t, mine, root+"/"); code != http.StatusNotFound {
		t.Errorf("sans l'adresse aléatoire : %d", code)
	}
}

func TestPairWebRefusesStrangers(t *testing.T) {
	w := newPairWeb(t)
	req, _ := http.NewRequest(http.MethodGet, w.URL, nil)
	req.Host = "malveillant.example"
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("autre nom d'hôte : %d", r.StatusCode)
	}

	w = newPairWeb(t)
	w.allowed = func(_, _ netip.AddrPort) bool { return false }
	if code, _ := get(t, browser(t), w.URL); code != http.StatusForbidden || w.owner != "" {
		t.Fatalf("autre compte : %d, page prise %v", code, w.owner != "")
	}
}

// La page lit l'issue avant l'arrêt du serveur, qui n'attend pas plus.
func TestPairWebEnds(t *testing.T) {
	w := newPairWeb(t)
	c := browser(t)
	get(t, c, w.URL)
	w.Update(proto.PairUpdate{State: proto.PairSucceeded, Device: &proto.DeviceInfo{Name: "Pixel"}})
	start := time.Now()
	closed := make(chan struct{})
	go func() { w.Close(); close(closed) }()
	_, body := get(t, c, w.URL+"state")
	var st pairWebState
	if err := json.Unmarshal([]byte(body), &st); err != nil || st.State != proto.PairSucceeded || !strings.Contains(st.Message, "Pixel") {
		t.Fatalf("%v %s", err, body)
	}
	<-closed
	if d := time.Since(start); d >= pairWebLinger {
		t.Errorf("arrêt en %s", d)
	}
	if _, err := c.Get(w.URL); err == nil {
		t.Error("page encore servie")
	}

	// Page jamais ouverte : arrêt immédiat.
	w = newPairWeb(t)
	start = time.Now()
	w.Close()
	if d := time.Since(start); d >= pairWebLinger {
		t.Errorf("arrêt sans page en %s", d)
	}
}

// Une invitation longue, d'un démon d'avant la v0.1.1, a aussi sa page.
func TestPairWebLongInvite(t *testing.T) {
	w, err := startPairWeb(proto.PairOffer{Invite: "teskatl1:" + strings.Repeat("aB3", 950), Expires: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	defer w.srv.Close()
	if code, page := get(t, browser(t), w.URL); code != http.StatusOK || !strings.Contains(page, `class="dense"`) {
		t.Fatalf("%d %s", code, page)
	}
}
