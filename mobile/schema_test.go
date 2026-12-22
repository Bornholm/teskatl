package mobile

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// Les fichiers de testdata/ figent le schéma JSON de la façade
// (SCHEMA.md) : chaque valeur s'encode exactement comme son fichier, et
// chaque fichier se relit en la même valeur. go test -run TestSchema
// -update les réécrit après un changement voulu, à reporter dans
// SCHEMA.md (et dans SchemaVersion s'il est incompatible).

var update = flag.Bool("update", false, "réécrire les fichiers de référence du schéma")

var (
	t0 = time.Date(2026, 12, 21, 9, 30, 0, 0, time.UTC)
	t1 = t0.Add(90 * time.Second)
)

const (
	machineID = "12D3KooWHhp1f7UoXcvbZ14RNSZms68AhVGZcMp7FbyLc6byVW9u"
	sessionID = "s-7f3a"
)

func intp(n int) *int { return &n }

func sampleMachine() machineView {
	return machineView{
		ID: machineID, Name: "Bureau", ProposedName: "poste",
		Addrs:      []string{"/ip4/192.168.1.19/udp/4001/quic-v1/p2p/" + machineID},
		Relays:     []string{"/dns4/relay.example.org/tcp/4001/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB"},
		Rendezvous: []string{},
		PairedAt:   t0, LastSeen: &t1, LastSync: &t1,
		Link:          linkView{State: LinkRelayed, Since: t1},
		KnownSessions: 2, ActiveSessions: 1, PendingApprovals: 1,
	}
}

func sampleApproval() proto.Approval {
	return proto.Approval{
		ID: "ap-1", TurnID: "t-3", Source: proto.ApprovalSourcePolicy,
		ToolCall: &proto.ToolCall{ID: "call-1", Name: "bash", Arguments: json.RawMessage(`{"command":"rm -rf build"}`), Status: proto.ToolPending},
		Deadline: &t1, RequestedAt: &t0,
	}
}

func sampleSession() sessionView {
	return sessionView{MachineID: machineID, SessionInfo: proto.SessionInfo{
		ID: sessionID, Agent: proto.Agent{Name: "test-agent", Version: "1.2.0"},
		Capabilities: []string{proto.CapStreaming, proto.CapSteer, proto.CapFollowUp, proto.CapCancel, proto.CapApprovals},
		Cwd:          "/home/dev/projet", AgentSessionID: "a-19", Model: "modele-x", Title: "Refonte",
		State: proto.StateAwaitingApproval, TurnID: "t-3",
		StartedAt: t0, LastActivity: t1, FirstSeq: 1, LastSeq: 42,
		Approvals: []proto.Approval{sampleApproval()},
		Extra:     proto.Extra{"test-agent": json.RawMessage(`{"thinking":"high"}`)},
	}}
}

func sampleRelay() relayView {
	const relay = "/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB"
	return relayView{
		Address: "https://relay.example.org", Kind: RelayURL,
		Relays:     []string{"/dns4/relay.example.org/udp/4002/quic-v1" + relay, "/dns4/relay.example.org/tcp/4002" + relay},
		Rendezvous: []string{"/dns4/relay.example.org/udp/4002/quic-v1" + relay},
		FetchedAt:  &t0, CheckedAt: &t0,
	}
}

func sampleRelayFailed() relayView {
	return relayView{
		Address: "https://relay.example.org", Kind: RelayURL, Relays: []string{}, Rendezvous: []string{}, CheckedAt: &t1,
		Failure: &failure{Code: CodeRelayCertificate, Message: "certificat de relay.example.org refusé : x509: certificate has expired or is not yet valid"},
	}
}

func sampleEvents() []eventView {
	return []eventView{
		{MachineID: machineID, SessionID: sessionID, Seq: 41, Time: t0, Event: proto.Event{
			Kind: proto.EventMessageStarted, TurnID: "t-3", MessageID: "m-5", Role: proto.RoleUser,
			Content: proto.TextContent("Lance les tests"), Key: "m-5",
			Origin: &proto.Origin{Kind: proto.OriginClient, Client: "Pixel", CommandID: "m-0f1e"},
		}},
		{MachineID: machineID, SessionID: sessionID, Seq: 42, Time: t1, Event: proto.Event{
			Kind: proto.EventApprovalRequested, TurnID: "t-3", Key: "ap-1", Approval: func() *proto.Approval { a := sampleApproval(); return &a }(),
		}},
	}
}

func sampleGap() eventView {
	return eventView{MachineID: machineID, SessionID: sessionID, Seq: 9, Time: t1,
		Event: proto.Event{Kind: proto.EventHistoryGap, Missing: 6}, Gap: &gapView{FromSeq: 4, ToSeq: 9}}
}

func sampleCommand(state string, f *failure) commandView {
	return commandView{
		ID: "m-0f1e", MachineID: machineID, SessionID: sessionID, Text: "Lance les tests\net corrige",
		Delivery: proto.DeliveryFollowUp, State: state, Failure: f, Undeliverable: f != nil && f.Code == proto.CodeSessionEnded,
		Attempts: 1, CreatedAt: t0, UpdatedAt: t1, Order: 7,
	}
}

func sampleUpload() transferView {
	return transferView{
		ID: "t-5b1c0e9a", MachineID: machineID, SessionID: sessionID, Direction: DirectionToAgent,
		FileID: "f-3c9a01d2e4b5", Name: "capture.png", Size: 482133, MimeType: "image/png",
		SHA256: "9f2c4e0a7d1b5c3e8f6a2d4b0c9e7f1a3b5d8c2e4f6a0b9c7d1e3f5a2b4c6d8e", State: TransferInProgress,
		Transferred: 262144, SourcePath: "/data/user/0/org.teskatl.app/files/attachments/capture.png",
		CommandID: "m-0f1e", CreatedAt: t0, UpdatedAt: t1,
	}
}

func sampleDownload(state string) transferView {
	v := transferView{
		ID: "t-9e2d7a11", MachineID: machineID, SessionID: sessionID, Direction: DirectionToClient,
		FileID: "f-77aa", Name: "rapport.md", Size: 2048, MimeType: "text/markdown",
		SHA256: "1d3f5b7a9c2e4f6a8b0c1d3e5f7a9b2c4d6e8f0a1b3c5d7e9f2a4b6c8d0e1f3a", Caption: "le rapport demandé",
		State: state, CreatedAt: t0, UpdatedAt: t1,
	}
	if state == TransferVerified {
		v.Transferred, v.DestPath, v.LocalPath = 2048, "/data/user/0/org.teskatl.app/files/received", "/data/user/0/org.teskatl.app/files/received/rapport.md"
	}
	return v
}

func TestSchema(t *testing.T) {
	m := sampleMachine()
	res := &proto.Resolution{Outcome: proto.OutcomeAccepted, DecidedBy: proto.Decider{Kind: proto.DeciderClient, Client: "Pixel", CommandID: "m-77"}}
	cases := map[string]any{
		"machines":            []machineView{m},
		"sessions":            []sessionView{sampleSession()},
		"event_message":       sampleEvents()[0],
		"event_gap":           sampleGap(),
		"history_page":        historyPage{Events: sampleEvents(), More: true},
		"command_queued":      sampleCommand(CommandQueued, nil),
		"command_rejected":    sampleCommand(CommandRejected, &failure{Code: proto.CodeSessionEnded, Message: "session terminée"}),
		"pair_succeeded":      pairResult{Outcome: PairSucceeded, Machine: &m},
		"pair_attempt_failed": pairResult{Outcome: PairAttemptFailed, Code: "4-lune-zebre-ocre", Remaining: intp(2)},
		"pair_failed":         pairResult{Outcome: PairFailed, Failure: &failure{Code: CodeMachineNotFound, Message: "aucune machine trouvée"}},
		"approval_applied":    approvalResult{Outcome: ApprovalApplied, Resolution: res},
		"approval_rejected":   approvalResult{Outcome: ApprovalRejected, Resolution: &proto.Resolution{Outcome: proto.OutcomeDenied, DecidedBy: proto.Decider{Kind: proto.DeciderLocalUI}}},
		"interrupt_refused":   interruptResult{Outcome: InterruptRefused, Failure: &failure{Code: proto.CodeTurnEnded}},
		"interrupt_requested": interruptResult{Outcome: InterruptRequested},
		"models_page": modelsPage{Total: 2, Models: []proto.ModelInfo{
			{ID: "acme/large", Name: "Large", Provider: "acme", Images: true, Reasoning: true, Context: 200000, Current: true, Favorite: true},
			{ID: "acme/small", Name: "Small", Provider: "acme", Context: 32000},
		}},
		"change_applied": changeResult{Outcome: ChangeApplied},
		"change_refused": changeResult{Outcome: ChangeRefused, Failure: &failure{Code: proto.CodeModelUnavailable, Message: "pas d'authentification pour acme"}},
		"event_model_changed": eventView{MachineID: machineID, SessionID: sessionID, Seq: 43, Time: t1, Event: proto.Event{
			Kind: proto.EventSessionUpdated, Model: "acme/large", Reasoning: &proto.Reasoning{Level: "medium", Levels: []string{"off", "medium", "high"}},
			Capabilities: []string{proto.CapModels, proto.CapReasoning, proto.CapImages}, Origin: &proto.Origin{Kind: proto.OriginClient, Client: "Pixel", CommandID: "m-81"},
		}},
		"question_applied":  questionResult{Outcome: QuestionApplied},
		"question_rejected": questionResult{Outcome: QuestionRejected, Failure: &failure{Code: proto.CodeQuestionClosed}},
		"question_answer":   questionAnswer{Answers: []proto.QuestionAnswer{{Question: 0, Options: []int{1}}, {Question: 1, Options: []int{0, 2}, Text: "et la CI", Note: "sans urgence"}}, Note: "merci"},
		"session_questions": func() sessionView {
			s := sampleSession()
			s.State, s.Approvals = proto.StateRunning, nil
			s.Capabilities = append(s.Capabilities, proto.CapQuestions)
			s.Questions = []proto.Questionnaire{{ID: "q-51c0", TurnID: "t-3", ToolCallID: "call-2", AskedAt: &t0, Questions: []proto.Question{
				{Header: "Base", Text: "Quelle base ?", FreeText: true, Options: []proto.QuestionOption{{Label: "SQLite", Description: "un fichier"}, {Label: "bbolt"}}},
				{Header: "Options", Text: "Quoi d'autre ?", Multiple: true, FreeText: true, Options: []proto.QuestionOption{{Label: "Tests"}, {Label: "Docs"}, {Label: "CI"}}},
			}}}
			s.Model, s.Reasoning = "acme/large", &proto.Reasoning{Level: "medium", Levels: []string{"off", "medium", "high"}}
			s.Capabilities = append(s.Capabilities, proto.CapModels, proto.CapReasoning, proto.CapImages)
			s.Tasks = &proto.TaskList{Items: []proto.Task{{ID: "1", Title: "Lire le code", Status: proto.TaskCompleted}, {ID: "2", Title: "Écrire les tests", Status: proto.TaskInProgress, Activity: "écrit les tests", DependsOn: []string{"1"}}}}
			return s
		}(),
		"pending_approvals": []pendingApproval{{MachineID: machineID, SessionID: sessionID, Cwd: "/home/dev/projet", CreatedAt: &t0, Approval: sampleApproval()}},
		"storage":           storageView{HistoryBytes: 182044, Events: 950, DatabaseBytes: 524288},
		"status":            statusView{SchemaVersion: SchemaVersion, Version: Version, DeviceID: "12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB", DeviceName: "Pixel", NetworkAvailable: true, Foreground: true, Machines: 1},
		"relay_resolved":    sampleRelay(),
		"relay_delegated": func() relayView {
			v := sampleRelay()
			v.Address, v.ServedBy = "https://example.org", "https://www.example.org/.well-known/teskatl.json"
			return v
		}(),
		"relay_failed":    sampleRelayFailed(),
		"failure":         failure{Code: CodeMachineUnreachable, Message: "lien non établi"},
		"options":         options{Rendezvous: []string{"/dns4/rdv.example.org/tcp/4001/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB"}, MDNS: func() *bool { b := true; return &b }(), SessionPollMillis: 5000, AppVersion: "0.1.0", LogLevel: "info"},
		"command_deleted": func() commandView { c := sampleCommand(CommandQueued, nil); c.Deleted = true; return c }(),
		"command_with_files": func() commandView {
			c := sampleCommand(CommandQueued, nil)
			c.Text, c.Attachments = "", []string{"t-5b1c0e9a"}
			return c
		}(),
		"transfer_upload":   sampleUpload(),
		"transfer_offered":  sampleDownload(TransferOffered),
		"transfer_verified": sampleDownload(TransferVerified),
		"transfer_failed": func() transferView {
			v := sampleDownload(TransferFailed)
			v.Transferred, v.DestPath = 2048, "/data/user/0/org.teskatl.app/files/received"
			v.Failure = &failure{Code: proto.CodeChecksumMismatch, Message: "empreinte reçue différente de l'empreinte annoncée"}
			return v
		}(),
		"transfer_deleted": func() transferView { v := sampleDownload(TransferVerified); v.Deleted = true; return v }(),
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := json.MarshalIndent(v, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			path := filepath.Join("testdata", name+".json")
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s a changé :\n%s", path, got)
			}
			// Le fichier se relit en la même valeur.
			back := reflect.New(reflect.TypeOf(v))
			if err := json.Unmarshal(want, back.Interface()); err != nil {
				t.Fatal(err)
			}
			again, _ := json.MarshalIndent(back.Elem().Interface(), "", "  ")
			if !bytes.Equal(append(again, '\n'), want) {
				t.Fatalf("%s ne se relit pas à l'identique :\n%s", path, again)
			}
		})
	}
}

// Les codes d'erreur traversent le pont en tête du message.
func TestCodedErrors(t *testing.T) {
	err := errorf(CodeMachineUnreachable, "lien non établi")
	if err.Error() != "[machine_unreachable] lien non établi" || CodeOf(err.Error()) != CodeMachineUnreachable {
		t.Fatalf("%q", err.Error())
	}
	if CodeOf("sans code") != "" || CodeOf("[ouvert") != "" {
		t.Fatal("code inventé")
	}
}
