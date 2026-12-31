package claudecode

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
)

// Les essais de ce fichier et de terminal_test.go lancent un vrai Claude Code
// interactif, dans un pseudo-terminal, avec sa configuration dans un répertoire
// temporaire. Un faux serveur de l'API Messages répond à la place du modèle :
// aucun compte ni quota n'est utilisé. Ils ne tournent qu'avec
// TESKATL_CLAUDE_CONFORMANCE=1, et demandent claude et script dans le PATH.

const fakeKey = "sk-ant-api03-factice-000000000000000000"

// machine est l'installation temporaire que partagent les lancements d'un
// essai : la conversation se reprend de l'un à l'autre.
type machine struct {
	claude, teskatl, plugin  string
	home, config, work, logs string
	api                      string
	fake                     *fakeAPI
	// env s'ajoute à l'environnement de Claude Code.
	env []string
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	if os.Getenv("TESKATL_CLAUDE_CONFORMANCE") != "1" {
		t.Skip("TESKATL_CLAUDE_CONFORMANCE=1 pour lancer Claude Code")
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude introuvable")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script introuvable")
	}
	plugin, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	m := &machine{claude: claude, plugin: plugin, teskatl: filepath.Join(dir, "teskatl"),
		home: filepath.Join(dir, "home"), config: filepath.Join(dir, "config"), work: filepath.Join(dir, "work"), logs: filepath.Join(dir, "logs")}
	for _, d := range []string{m.home, m.config, m.work, m.logs} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("go", "build", "-o", m.teskatl, "github.com/bornholm/teskatl/cmd/teskatl").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	conf, _ := json.Marshal(map[string]any{
		"hasCompletedOnboarding": true, "theme": "dark",
		"customApiKeyResponses": map[string]any{"approved": []string{fakeKey[len(fakeKey)-20:]}},
		"projects":              map[string]any{m.work: map[string]any{"hasTrustDialogAccepted": true}},
	})
	if err := os.WriteFile(filepath.Join(m.config, ".claude.json"), conf, 0o600); err != nil {
		t.Fatal(err)
	}
	m.fake = &fakeAPI{work: m.work}
	srv := httptest.NewServer(m.fake)
	t.Cleanup(srv.Close)
	m.api = srv.URL
	return m
}

// terminal est un Claude Code en marche ; ce qui y est écrit est tapé.
type terminal struct {
	io.Writer
	screen string // fichier de ce qui s'affiche
	stop   func()
}

func (m *machine) start(t testing.TB, socket string, args ...string) *terminal {
	t.Helper()
	n := time.Now().UnixNano()
	screen := filepath.Join(m.logs, fmt.Sprintf("%d.screen", n))
	debug := filepath.Join(m.logs, fmt.Sprintf("%d.debug", n))
	if m.plugin != "" {
		args = append([]string{"--plugin-dir", m.plugin}, args...)
	}
	args = append([]string{m.claude, "--permission-mode", "default", "--debug-file", debug}, args...)
	cmd := exec.Command("script", "-q", "-f", "-c", "stty cols 120 rows 40; exec '"+strings.Join(args, "' '")+"'", screen)
	cmd.Dir = m.work
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "TERM=xterm-256color", "LANG=C.UTF-8", "SHELL=/bin/sh", "HOME=" + m.home, "CLAUDE_CONFIG_DIR=" + m.config,
		"ANTHROPIC_BASE_URL=" + m.api, "ANTHROPIC_API_KEY=" + fakeKey,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1",
		"TESKATL_BIN=" + m.teskatl, "TESKATL_SOCKET=" + socket, "TESKATL_NO_SPAWN=1", "TESKATL_BRIDGE_LOG=" + filepath.Join(m.logs, "bridge.log"),
	}
	cmd.Env = append(cmd.Env, m.env...)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = r
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			if dir := os.Getenv("TESKATL_CLAUDE_LOGS"); dir != "" {
				_ = os.CopyFS(filepath.Join(dir, fmt.Sprint(n)), os.DirFS(m.logs))
			}
		}
	})
	stopped := false
	return &terminal{Writer: w, screen: screen, stop: func() {
		if stopped {
			return
		}
		stopped = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
		w.Close()
		r.Close()
	}}
}

func TestClaudeCodeConformance(t *testing.T) {
	m := newMachine(t)
	launch := func(args ...string) conformance.Launcher {
		return func(t testing.TB, socket string) func() { return m.start(t, socket, args...).stop }
	}
	conformance.Run(t, launch(), conformance.Options{
		Timeout:        20 * time.Second,
		Prompt:         "Réponds seulement : bonjour",
		Relaunch:       launch("--continue"),
		ApprovalPrompt: "OUTIL",
		CancelPrompt:   "LONG",
		OfferPrompt:    "ENVOI %s",
		QuestionPrompt: "QUESTION",
		Repeat:         5,
	})
}

// fakeAPI est un faux serveur de l'API Messages. Le dernier message de la
// personne choisit la réponse :
//
//	OUTIL     un appel à Bash, soumis à approbation, puis un texte
//	QUESTION  un appel à AskUserQuestion, puis un texte
//	CHOIX     le même, avec deux questions, dont une à choix multiple
//	ENVOI f   un appel à send_to_phone pour le fichier f, puis un texte
//	LONG      un texte qui dure
//	PANNE     une erreur
//	sinon     « Bonjour. », avec un bloc de raisonnement
type fakeAPI struct {
	work string
	n    atomic.Int64
	// asked est ce que demande la dernière requête : modèle et niveau.
	asked atomic.Value
	// body est cette requête.
	body atomic.Value
}

var keyword = regexp.MustCompile(`OUTIL|QUESTION|CHOIX|ENVOI|LONG|PANNE`)

// midTurn reconnaît une consigne d'un mod lue pendant un tour.
var midTurn = regexp.MustCompile(`sent a new message while you were working:\n(.*)\n`)

type block struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Content json.RawMessage `json:"content"`
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("content-type", "application/json")
	if r.URL.Path != "/v1/messages" {
		io.WriteString(w, `{"data":[],"input_tokens":1}`)
		return
	}
	var req struct {
		Model        string
		OutputConfig struct{ Effort string } `json:"output_config"`
		Stream       bool
		Tools        []json.RawMessage
		Messages     []struct {
			Role    string
			Content json.RawMessage
		}
	}
	body, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Ce que la personne a dit depuis la dernière réponse, et s'il y a un
	// résultat d'outil.
	var said []string
	last, result := "", false
	for _, m := range slices.Backward(req.Messages) {
		if m.Role == "assistant" {
			break
		}
		var text string
		var blocks []block
		if json.Unmarshal(m.Content, &text) == nil {
			blocks = []block{{Type: "text", Text: text}}
		} else {
			_ = json.Unmarshal(m.Content, &blocks)
		}
		for _, b := range blocks {
			switch {
			case b.Type == "tool_result":
				result = true
			case midTurn.MatchString(b.Text):
				said = append(said, "["+midTurn.FindStringSubmatch(b.Text)[1]+"]")
			case m.Role == "user" && b.Type == "text" && !strings.HasPrefix(b.Text, "<system-reminder>"):
				said = append(said, b.Text)
			}
		}
		if last == "" && len(said) > 0 {
			last = said[len(said)-1]
		}
	}
	n := f.n.Add(1)
	id := fmt.Sprintf("msg_%d", n)
	usage := map[string]int{"input_tokens": 1, "output_tokens": 1}
	if len(req.Tools) == 0 || !req.Stream {
		// Requêtes annexes, comme le titre de la conversation.
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "type": "message", "role": "assistant", "model": req.Model, "content": []any{map[string]string{"type": "text", "text": "Titre"}}, "stop_reason": "end_turn", "usage": usage})
		return
	}
	f.body.Store(string(body))
	f.asked.Store(req.Model + " " + req.OutputConfig.Effort)
	word := keyword.FindString(last)
	if word != "" {
		// Une nouvelle demande, après un outil interrompu.
		result = false
	}
	words, pause := []string{"Bon", "jour", "."}, time.Millisecond
	var tool string
	var input any
	switch {
	case result && len(said) > 0:
		words = []string{"Lu : ", strings.Join(said, " ")}
	case result:
		words = []string{"Fini."}
	case word == "OUTIL":
		words = []string{"Je lance."}
		tool, input = "Bash", map[string]string{"command": "touch " + filepath.Join(f.work, fmt.Sprintf("temoin%d", n)), "description": "Crée un témoin"}
	case word == "QUESTION" || word == "CHOIX":
		words = nil
		questions := []any{map[string]any{"question": "Quelle couleur ?", "header": "Couleur", "multiSelect": false,
			"options": []any{map[string]string{"label": "Rouge", "description": "r"}, map[string]string{"label": "Vert", "description": "v"}}}}
		if word == "CHOIX" {
			questions = append(questions, map[string]any{"question": "Quoi d'autre ?", "header": "Options", "multiSelect": true,
				"options": []any{map[string]string{"label": "Tests", "description": "t"}, map[string]string{"label": "Docs, en ligne", "description": "d"}}})
		}
		tool, input = "AskUserQuestion", map[string]any{"questions": questions}
	case word == "ENVOI":
		words = nil
		tool, input = "mcp__teskatl__send_to_phone", map[string]string{"path": strings.TrimSpace(strings.TrimPrefix(last, word)), "note": "Le fichier"}
	case word == "LONG":
		words, pause = slices.Repeat([]string{"encore "}, 300), 50*time.Millisecond
	case word == "PANNE":
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"panne factice"}}`)
		return
	}

	w.Header().Set("content-type", "text/event-stream")
	send := func(kind string, data map[string]any) {
		data["type"] = kind
		b, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
		w.(http.Flusher).Flush()
	}
	send("message_start", map[string]any{"message": map[string]any{"id": id, "type": "message", "role": "assistant", "model": req.Model, "content": []any{}, "usage": usage}})
	index := 0
	add := func(start map[string]any, deltas ...map[string]any) {
		send("content_block_start", map[string]any{"index": index, "content_block": start})
		for _, d := range deltas {
			if r.Context().Err() != nil {
				return
			}
			send("content_block_delta", map[string]any{"index": index, "delta": d})
			time.Sleep(pause)
		}
		send("content_block_stop", map[string]any{"index": index})
		index++
	}
	if word == "" && !result {
		add(map[string]any{"type": "thinking", "thinking": "", "signature": ""},
			map[string]any{"type": "thinking_delta", "thinking": "Je salue."}, map[string]any{"type": "signature_delta", "signature": "x"})
	}
	if len(words) > 0 {
		deltas := make([]map[string]any, len(words))
		for i, s := range words {
			deltas[i] = map[string]any{"type": "text_delta", "text": s}
		}
		add(map[string]any{"type": "text", "text": ""}, deltas...)
	}
	stop := "end_turn"
	if tool != "" {
		b, _ := json.Marshal(input)
		add(map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", n), "name": tool, "input": map[string]any{}}, map[string]any{"type": "input_json_delta", "partial_json": string(b)})
		stop = "tool_use"
	}
	send("message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop}, "usage": map[string]int{"output_tokens": 5}})
	send("message_stop", map[string]any{})
}
