package proto

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "réécrit les fichiers de référence")

var t0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

var deadline = t0.Add(5 * time.Minute)

var historyAt = t0.Add(-48 * time.Hour)

var sampleQuestionnaire = Questionnaire{
	ID: "q-51c0", TurnID: "t1", ToolCallID: "call-3", AskedAt: &t0,
	Questions: []Question{
		{Header: "Base", Text: "Quelle base ?", FreeText: true, Options: []QuestionOption{{Label: "SQLite", Description: "un fichier"}, {Label: "bbolt", Preview: true}}},
		{Header: "Options", Text: "Quoi d'autre ?", Multiple: true, FreeText: true, Options: []QuestionOption{{Label: "Tests"}, {Label: "Docs"}, {Label: "CI"}}},
	},
}

// samples donne un exemple de chaque message. Chaque exemple a son fichier
// de référence dans testdata, qui fixe le format sur le fil.
var samples = []struct {
	name string
	msg  Message
}{
	{"hello", &Hello{
		Versions:       []int{1},
		Agent:          Agent{Name: "example-agent", Version: "2.3.0"},
		Capabilities:   []string{CapStreaming, CapSteer, CapFollowUp, CapLocalUI},
		Cwd:            "/home/dev/project",
		AgentSessionID: "c0ffee",
		Model:          "provider/model-x",
		Link:           &Link{Relation: RelationResumes, AgentSessionID: "beef"},
		Stream:         "s-19a2b",
		Extra:          Extra{"example-agent": json.RawMessage(`{"session_file":"/tmp/s.jsonl"}`)},
	}},
	{"client_hello", &ClientHello{Versions: []int{1}, Client: "teskatl-cli", ClientVersion: "dev"}},
	{"client_hello_device", &ClientHello{Versions: []int{1}, Client: "teskatl-mobile", ClientVersion: "0.1", DeviceName: "Pixel 9"}},
	{"welcome_adapter", &Welcome{Version: 1, SessionID: "a1b2c3d4e5f6", Resumed: true, Received: 17}},
	{"welcome_client", &Welcome{Version: 1}},
	{"refused", &Refused{Code: CodeUnsupportedVersion, Message: "aucune version commune", Versions: []int{1}}},
	{"event_turn_started", &EventMsg{Event: Event{Kind: EventTurnStarted, TurnID: "t1"}}},
	{"event_message_started_user", &EventMsg{Event: Event{
		Kind: EventMessageStarted, TurnID: "t1", MessageID: "m1", Role: RoleUser,
		Content: TextContent("Bonjour\nsur deux lignes"),
		Origin:  &Origin{Kind: OriginClient, CommandID: "cmd-1"},
	}}},
	{"event_message_delta", &EventMsg{Event: Event{Kind: EventMessageDelta, MessageID: "m2", Part: PartText, Text: "Bon"}}},
	{"event_message_ended", &EventMsg{Seq: 18, Event: Event{
		Kind: EventMessageEnded, TurnID: "t1", MessageID: "m2", Role: RoleAgent, Status: MessageComplete, Key: "e-42",
		Content: []Content{{Type: ContentThought, Text: "réfléchir"}, {Type: ContentText, Text: "Bonjour."}},
	}}},
	{"event_tool_call_started", &EventMsg{Event: Event{Kind: EventToolCallStarted, TurnID: "t1", ToolCall: &ToolCall{
		ID: "call-1", Name: "read", Status: ToolInProgress, Arguments: json.RawMessage(`{"path":"README.md"}`),
	}}}},
	{"event_tool_call_ended", &EventMsg{Event: Event{Kind: EventToolCallEnded, TurnID: "t1", ToolCall: &ToolCall{
		ID: "call-1", Status: ToolFailed, Output: "fichier introuvable", Truncated: true,
	}}}},
	{"event_turn_ended", &EventMsg{Event: Event{Kind: EventTurnEnded, TurnID: "t1", StopReason: StopEndTurn}}},
	{"event_history_gap", &EventMsg{Event: Event{Kind: EventHistoryGap, Missing: 12}}},
	{"history_dated", &History{Seq: 2, Events: []Event{
		{Kind: EventMessageEnded, MessageID: "h2", Role: RoleAgent, Content: TextContent("fait"), Status: MessageComplete, Key: "e-2", At: &historyAt},
	}}},
	{"history", &History{Seq: 1, Events: []Event{
		{Kind: EventMessageStarted, MessageID: "h1", Role: RoleUser, Content: TextContent("avant"), Key: "e-1"},
		{Kind: EventMessageEnded, MessageID: "h1", Role: RoleUser, Content: TextContent("avant"), Status: MessageComplete, Key: "e-1"},
		{Kind: EventToolCallStarted, Key: "call-1", ToolCall: &ToolCall{ID: "call-1", Name: "read", Arguments: json.RawMessage(`{"path":"a"}`)}},
		{Kind: EventToolCallEnded, Key: "call-1", ToolCall: &ToolCall{ID: "call-1", Status: ToolCompleted, Output: "contenu"}},
	}}},
	{"bye", &Bye{Reason: EndFork}},
	{"prompt", &Prompt{
		CommandID: "cmd-1", SessionID: "a1b2c3d4e5f6", Delivery: DeliverySteer,
		Content: []Content{{Type: ContentText, Text: "Regarde ça"}, {Type: ContentImage, Data: "iVBORw0KGgo=", MimeType: "image/png"}},
		Origin:  &Origin{Kind: OriginClient, Client: "teskatl-cli"},
	}},
	{"command_ack_received", &CommandAck{CommandID: "cmd-1", SessionID: "a1b2c3d4e5f6", Status: AckReceived}},
	{"command_ack_rejected", &CommandAck{CommandID: "cmd-2", Status: AckRejected, Code: CodeCapabilityMissing, Message: "la session ne déclare pas steer"}},
	{"approval_request", &ApprovalRequest{Seq: 19, Approval: Approval{
		ID: "ap-7f3a", TurnID: "t1", Source: ApprovalSourcePolicy, Deadline: &deadline,
		ToolCall: &ToolCall{ID: "call-2", Name: "bash", Arguments: json.RawMessage(`{"command":"rm -r build"}`)},
	}}},
	{"approval_result", &ApprovalResult{Seq: 20, ApprovalID: "ap-7f3a", Resolution: Resolution{
		Outcome: OutcomeAccepted, DecidedBy: Decider{Kind: DeciderClient, Client: "teskatl-cli", CommandID: "cmd-3"},
	}}},
	{"approval_result_local", &ApprovalResult{ApprovalID: "ap-7f3a", Resolution: Resolution{Outcome: OutcomeDenied, DecidedBy: Decider{Kind: DeciderLocalUI}}}},
	{"approval_result_cancelled", &ApprovalResult{ApprovalID: "ap-7f3a", Resolution: Resolution{Outcome: OutcomeCancelled, DecidedBy: Decider{Kind: DeciderCancellation}, Reason: "tour interrompu"}}},
	{"approval_reply", &ApprovalReply{CommandID: "cmd-3", SessionID: "a1b2c3d4e5f6", ApprovalID: "ap-7f3a", Decision: DecisionAccept}},
	{"approval_reply_adapter", &ApprovalReply{CommandID: "cmd-3", ApprovalID: "ap-7f3a", Decision: DecisionDeny, Origin: &Origin{Kind: OriginClient, Client: "teskatl-cli"}}},
	{"cancel", &Cancel{CommandID: "cmd-4", SessionID: "a1b2c3d4e5f6", TurnID: "t1"}},
	{"command_ack_approval_resolved", &CommandAck{CommandID: "cmd-5", SessionID: "a1b2c3d4e5f6", Status: AckRejected, Code: CodeApprovalResolved,
		Message: "la demande est déjà tranchée", Resolution: &Resolution{Outcome: OutcomeExpired, DecidedBy: Decider{Kind: DeciderExpiry}}}},
	{"command_ack_turn_ended", &CommandAck{CommandID: "cmd-6", Status: AckRejected, Code: CodeTurnEnded, Message: "le tour t1 est terminé"}},
	{"record_approval_requested", &RecordMsg{Record{SessionID: "a1b2c3d4e5f6", Seq: 43, Time: t0, Event: Event{Kind: EventApprovalRequested, TurnID: "t1", Key: "ap-7f3a", Approval: &Approval{
		ID: "ap-7f3a", TurnID: "t1", Source: ApprovalSourceAgent,
		ToolCall: &ToolCall{ID: "call-2", Name: "write", Arguments: json.RawMessage(`{"path":"a.txt"}`)},
	}, Origin: &Origin{Kind: OriginDaemon}}}}},
	{"record_approval_resolved", &RecordMsg{Record{SessionID: "a1b2c3d4e5f6", Seq: 44, Time: t0, Event: Event{Kind: EventApprovalResolved, TurnID: "t1", Key: "ap-7f3a", Approval: &Approval{
		ID: "ap-7f3a", TurnID: "t1", Source: ApprovalSourceAgent,
		ToolCall:   &ToolCall{ID: "call-2", Name: "write"},
		Resolution: &Resolution{Outcome: OutcomeDenied, DecidedBy: Decider{Kind: DeciderLocalUI}},
	}, Origin: &Origin{Kind: OriginDaemon}}}}},
	{"event_tool_call_pending", &EventMsg{Event: Event{Kind: EventToolCallStarted, TurnID: "t1", Key: "call-2", ToolCall: &ToolCall{ID: "call-2", Name: "bash", Status: ToolPending, Arguments: json.RawMessage(`{"command":"ls"}`)}}}},
	{"event_tool_call_refused", &EventMsg{Event: Event{Kind: EventToolCallEnded, TurnID: "t1", Key: "call-2", ToolCall: &ToolCall{ID: "call-2", Status: ToolRefused, Output: "refusé"}}}},
	{"sessions_awaiting_approval", &Sessions{ID: "r7", Sessions: []SessionInfo{{
		ID: "a1b2c3d4e5f6", Agent: Agent{Name: "example-agent"}, Capabilities: []string{CapApprovals, CapCancel}, Cwd: "/w",
		State: StateAwaitingApproval, TurnID: "t1", StartedAt: t0, LastActivity: t0, FirstSeq: 1, LastSeq: 9,
		Approvals: []Approval{{ID: "ap-7f3a", TurnID: "t1", Source: ApprovalSourcePolicy, ToolCall: &ToolCall{ID: "call-2", Name: "bash"}}},
	}}}},
	{"hello_running", &Hello{Versions: []int{1}, Agent: Agent{Name: "example-agent"}, Capabilities: []string{CapCancel}, Cwd: "/w", AgentSessionID: "c0ffee", State: StateRunning, TurnID: "t3"}},
	{"event_local_prompt_opened", &EventMsg{Seq: 32, Event: Event{Kind: EventLocalPromptOpened, TurnID: "t1", LocalPrompt: &LocalPrompt{Kind: PromptConfirm, Title: "Lancer rm -rf build ?"}}}},
	{"event_local_prompt_closed", &EventMsg{Seq: 33, Event: Event{Kind: EventLocalPromptClosed, TurnID: "t1"}}},
	{"hello_local_prompt", &Hello{Versions: []int{1}, Agent: Agent{Name: "example-agent"}, Capabilities: []string{CapLocalUI}, Cwd: "/w", AgentSessionID: "c0ffee",
		State: StateRunning, TurnID: "t1", LocalPrompt: &LocalPrompt{Kind: PromptOther}}},
	{"sessions_local_prompt", &Sessions{ID: "r7", Sessions: []SessionInfo{{
		ID: "a1b2c3d4e5f6", Agent: Agent{Name: "example-agent"}, Capabilities: []string{CapLocalUI}, Cwd: "/w",
		State: StateRunning, TurnID: "t1", StartedAt: t0, LastActivity: t0, FirstSeq: 1, LastSeq: 9,
		LocalPrompt: &LocalPrompt{Kind: PromptConfirm, Title: "Lancer rm -rf build ?", OpenedAt: &t0},
	}}}},
	{"question_reply", &QuestionReply{CommandID: "cmd-9", SessionID: "a1b2c3d4e5f6", QuestionnaireID: "q-51c0", Note: "plutôt vite",
		Answers: []QuestionAnswer{{Question: 0, Options: []int{1}}, {Question: 1, Options: []int{0, 2}, Text: "et du café", Note: "sans sucre"}}}},
	{"question_reply_decline", &QuestionReply{CommandID: "cmd-10", QuestionnaireID: "q-51c0", Decline: true, Origin: &Origin{Kind: OriginClient, Client: "Pixel"}}},
	{"event_question_asked", &EventMsg{Seq: 34, Event: Event{Kind: EventQuestionAsked, TurnID: "t1", Key: "q-51c0", Questionnaire: &sampleQuestionnaire}}},
	{"event_question_closed", &EventMsg{Seq: 35, Event: Event{Kind: EventQuestionClosed, TurnID: "t1", Key: "q-51c0", Questionnaire: &Questionnaire{
		ID: "q-51c0", Questions: []Question{{Text: "Quelle base ?", Options: []QuestionOption{{Label: "SQLite"}, {Label: "bbolt"}}}},
		Resolution: &QuestionResolution{Outcome: QuestionAnswered, Answers: []QuestionAnswer{{Question: 0, Options: []int{0}}}, DecidedBy: Decider{Kind: DeciderClient, Client: "Pixel", CommandID: "cmd-9"}},
	}}}},
	{"event_tasks_updated", &EventMsg{Seq: 36, Event: Event{Kind: EventTasksUpdated, TurnID: "t1", Tasks: &TaskList{Items: []Task{
		{ID: "1", Title: "Lire le code", Status: TaskCompleted}, {ID: "2", Title: "Écrire les tests", Status: TaskInProgress, Activity: "écrit les tests", DependsOn: []string{"1"}},
	}}}}},
	{"event_tasks_cleared", &EventMsg{Seq: 37, Event: Event{Kind: EventTasksUpdated, Tasks: &TaskList{Items: []Task{}}}}},
	{"event_message_extension", &EventMsg{Seq: 38, Event: Event{Kind: EventMessageEnded, MessageID: "m3", Role: RoleAgent, Status: MessageComplete, Content: TextContent("Sous-agent terminé"), Origin: &Origin{Kind: OriginExtension, Name: "subagents"}}}},
	{"sessions_questions", &Sessions{ID: "r7", Sessions: []SessionInfo{{
		ID: "a1b2c3d4e5f6", Agent: Agent{Name: "example-agent"}, Capabilities: []string{CapQuestions}, Cwd: "/w",
		State: StateRunning, TurnID: "t1", StartedAt: t0, LastActivity: t0, FirstSeq: 1, LastSeq: 9,
		Questions: []Questionnaire{sampleQuestionnaire}, Tasks: &TaskList{Items: []Task{{ID: "1", Title: "Lire le code", Status: TaskPending}}},
	}}}},
	{"list_models", &ListModels{ID: "r14", SessionID: "a1b2c3d4e5f6", Query: "sonnet", Offset: 100, Limit: 50}},
	{"list_models_adapter", &ListModels{ID: "d1"}},
	{"models", &Models{ID: "r14", Total: 2, Models: []ModelInfo{
		{ID: "acme/large", Name: "Large", Provider: "acme", Images: true, Reasoning: true, Context: 200000, Current: true, Favorite: true},
		{ID: "acme/small", Name: "Small", Provider: "acme", Context: 32000},
	}}},
	{"set_model", &SetModel{CommandID: "cmd-11", SessionID: "a1b2c3d4e5f6", Model: "acme/small"}},
	{"set_title", &SetTitle{CommandID: "cmd-13", Title: "Refonte du menu", Origin: &Origin{Kind: OriginClient, Client: "Pixel"}}},
	{"set_reasoning", &SetReasoning{CommandID: "cmd-12", Level: "high", Origin: &Origin{Kind: OriginClient, Client: "Pixel"}}},
	{"event_model_changed", &EventMsg{Seq: 39, Event: Event{Kind: EventSessionUpdated, Model: "acme/large", Reasoning: &Reasoning{Level: "medium", Levels: []string{"off", "medium", "high"}},
		Capabilities: []string{CapModels, CapReasoning, CapImages}, Origin: &Origin{Kind: OriginClient, Client: "Pixel", CommandID: "cmd-11"}}}},
	{"command_ack_model_unavailable", &CommandAck{CommandID: "cmd-11", Status: AckRejected, Code: CodeModelUnavailable, Message: "pas d'authentification pour acme"}},
	{"file_announce", &FileAnnounce{ID: "r8", SessionID: "a1b2c3d4e5f6", File: FileInfo{
		Name: "capture.png", Size: 48213, MimeType: "image/png", Direction: DirectionToAgent,
		SHA256: "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
	}}},
	{"file_announce_resume", &FileAnnounce{ID: "r9", SessionID: "a1b2c3d4e5f6", File: FileInfo{ID: "f-3c9a01d2e4b5"}}},
	{"file_status", &FileStatus{ID: "r9", File: FileInfo{
		ID: "f-3c9a01d2e4b5", Name: "capture.png", Size: 48213, MimeType: "image/png", Direction: DirectionToAgent,
		SHA256: "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08", State: FileInProgress, Received: 32768,
		SessionID: "a1b2c3d4e5f6", CreatedAt: &t0,
	}}},
	{"file_status_failed", &FileStatus{ID: "r10", File: FileInfo{
		ID: "f-3c9a01d2e4b5", Name: "capture.png", Size: 48213, Direction: DirectionToAgent, State: FileFailed,
		Code: CodeChecksumMismatch, Error: "empreinte différente de l'empreinte annoncée",
	}}},
	{"file_write", &FileWrite{ID: "r10", SessionID: "s-7f3a", FileID: "f-3c9a01d2e4b5", Offset: 32768, Data: []byte("morceau")}},
	{"file_read", &FileRead{ID: "r11", SessionID: "s-7f3a", FileID: "f-77aa", Offset: 0, Length: 262144}},
	{"file_data", &FileData{ID: "r11", FileID: "f-77aa", Offset: 0, Data: []byte("# Rapport\n"), EOF: true}},
	{"list_files", &ListFiles{ID: "r12", SessionID: "a1b2c3d4e5f6"}},
	{"files", &Files{ID: "r12", Files: []FileInfo{{ID: "f-77aa", Name: "rapport.md", Size: 10, MimeType: "text/markdown", Direction: DirectionToClient, State: FileVerified, Caption: "le rapport"}}}},
	{"file_offer", &FileOffer{OfferID: "o-1", Path: "/home/dev/project/rapport.md", Name: "rapport.md", Caption: "le rapport", Size: 10,
		SHA256: "5e8ad4b0c0b5b8e0b9e2c5a6f1d1c4c5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1"}},
	{"file_offer_result", &FileOfferResult{OfferID: "o-1", Status: AckAccepted, File: &FileInfo{
		ID: "f-77aa", Name: "rapport.md", Size: 10, MimeType: "text/markdown", Direction: DirectionToClient, State: FileVerified,
	}}},
	{"file_offer_result_refused", &FileOfferResult{OfferID: "o-2", Status: AckRejected, Code: CodeFileTooLarge, Message: "le fichier dépasse 64 Mio"}},
	{"prompt_file", &Prompt{CommandID: "cmd-7", SessionID: "a1b2c3d4e5f6", Content: []Content{
		{Type: ContentText, Text: "Voici le journal"}, {Type: ContentFile, File: &FileInfo{ID: "f-3c9a01d2e4b5"}},
	}}},
	{"prompt_file_adapter", &Prompt{CommandID: "cmd-7", Delivery: DeliveryStandard, Content: []Content{
		{Type: ContentText, Text: "Voici le journal"},
		{Type: ContentFile, File: &FileInfo{ID: "f-3c9a01d2e4b5", Name: "app.log", Size: 812, MimeType: "text/plain", State: FileVerified,
			SHA256: "2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae", Path: "/home/dev/.local/state/teskatl/files/f-3c9a01d2e4b5"}},
	}, Origin: &Origin{Kind: OriginClient, Client: "teskatl-cli"}}},
	{"record_file_offered", &RecordMsg{Record{SessionID: "a1b2c3d4e5f6", Seq: 51, Time: t0, Event: Event{Kind: EventFileOffered, TurnID: "t2", Key: "f-77aa",
		File:   &FileInfo{ID: "f-77aa", Name: "rapport.md", Size: 10, MimeType: "text/markdown", Direction: DirectionToClient, State: FileVerified, Caption: "le rapport", SHA256: "5e8ad4b0c0b5b8e0b9e2c5a6f1d1c4c5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1"},
		Origin: &Origin{Kind: OriginAgent}}}}},
	{"event_file_received", &EventMsg{Seq: 30, Event: Event{Kind: EventFileReceived, TurnID: "t2", Key: "f-3c9a01d2e4b5",
		File: &FileInfo{ID: "f-3c9a01d2e4b5", Name: "app.log", Size: 812, MimeType: "text/plain", Path: ".teskatl/inbox/app.log"}}}},
	{"get_status", &GetStatus{ID: "r1"}},
	{"status", &Status{ID: "r1", Version: "dev", ProtocolVersion: 1, PID: 4242, Socket: "/run/user/1000/teskatl/daemon.sock", StartedAt: t0, Sessions: 3, ActiveSessions: 2, Adapters: 2, Clients: 1}},
	{"list_sessions", &ListSessions{ID: "r2"}},
	{"sessions", &Sessions{ID: "r2", Sessions: []SessionInfo{{
		ID: "a1b2c3d4e5f6", Agent: Agent{Name: "example-agent", Version: "2.3.0"},
		Capabilities: []string{CapStreaming}, Cwd: "/home/dev/project", AgentSessionID: "c0ffee",
		State: StateRunning, StartedAt: t0, LastActivity: t0.Add(time.Minute), FirstSeq: 1, LastSeq: 42,
		Link: &Link{Relation: RelationFollows, AgentSessionID: "beef", SessionID: "0011223344ff"},
	}}}},
	{"subscribe", &Subscribe{ID: "r3", SessionID: "a1b2c3d4e5f6", AfterSeq: 41}},
	{"subscribed", &Subscribed{ID: "r3", Session: SessionInfo{ID: "a1b2c3d4e5f6", Agent: Agent{Name: "example-agent"}, Capabilities: []string{}, Cwd: "/w", State: StateIdle, StartedAt: t0, LastActivity: t0}}},
	{"subscribed_gap", &Subscribed{ID: "r6", Gap: true, Session: SessionInfo{ID: "a1b2c3d4e5f6", Agent: Agent{Name: "example-agent"}, Capabilities: []string{}, Cwd: "/w", State: StateIdle, StartedAt: t0, LastActivity: t0, FirstSeq: 250, LastSeq: 380}}},
	{"unsubscribe", &Unsubscribe{ID: "r4", SessionID: "a1b2c3d4e5f6"}},
	{"record", &RecordMsg{Record{SessionID: "a1b2c3d4e5f6", Seq: 42, Time: t0, Event: Event{Kind: EventStateChanged, State: StateIdle}}}},
	{"error", &Error{ID: "r5", Code: CodeUnknownSession, Message: "session inconnue : zz"}},
	{"error_cursor_expired", &Error{SessionID: "a1b2c3d4e5f6", Code: CodeCursorExpired, Message: "journal purgé pendant le rejeu"}},
	{"status_device", &Status{ID: "r8", Version: "dev", ProtocolVersion: 1, Sessions: 1, ActiveSessions: 1, Adapters: 1,
		Reach: &MachineReach{Addrs: []string{"/ip4/192.0.2.10/udp/41000/quic-v1"}, Relays: []string{"/dns4/relais.example/udp/4002/quic-v1/p2p/12D3KooWRelay"}, Rendezvous: []string{"/dns4/relais.example/udp/4002/quic-v1/p2p/12D3KooWRelay"}}}},
	{"status_remote", &Status{ID: "r8", Version: "dev", ProtocolVersion: 1, PID: 4242, Socket: "/run/user/1000/teskatl/daemon.sock", StartedAt: t0, Sessions: 1, ActiveSessions: 1, Adapters: 1, Clients: 1,
		Remote: &RemoteStatus{PeerID: "12D3KooWMachine", Name: "poste", Listen: []string{"/ip4/0.0.0.0/udp/0/quic-v1"}, Addrs: []string{"/ip4/192.0.2.10/udp/41000/quic-v1/p2p/12D3KooWMachine"},
			Relays: []RelayStatus{{Addr: "/dns4/relais.example/udp/4002/quic-v1/p2p/12D3KooWRelay", Connected: true, Reserved: true}}, Devices: 1,
			Rendezvous:       []string{"/dns4/relais.example/udp/4002/quic-v1/p2p/12D3KooWRelay"},
			RendezvousStatus: []RendezvousStatus{{Addr: "/dns4/relais.example/udp/4002/quic-v1/p2p/12D3KooWRelay", Registered: true, At: &t0}},
			Connected:        []DeviceInfo{{ID: "12D3KooWPhone", Name: "Pixel", PairedAt: t0, Connected: true, Path: "relayed"}}}}},
	{"pair_start", &PairStart{ID: "r9", TTL: 300, Attempts: 3}},
	{"pair_offer", &PairOffer{ID: "r9", Code: "482-abeille-acier-aigle", Invite: "teskatl1:oWJpZA", Expires: deadline, Attempts: 3, Machine: "poste", PeerID: "12D3KooWMachine"}},
	{"pair_update_failed", &PairUpdate{ID: "r9", State: PairAttemptFailed, Remaining: 2, Message: "code d'appairage refusé"}},
	{"pair_update_succeeded", &PairUpdate{ID: "r9", State: PairSucceeded, Remaining: 2, Device: &DeviceInfo{ID: "12D3KooWPhone", Name: "Pixel", PairedAt: t0}}},
	{"list_devices", &ListDevices{ID: "r10"}},
	{"devices", &Devices{ID: "r10", Devices: []DeviceInfo{{ID: "12D3KooWPhone", Name: "Pixel", PairedAt: t0, LastSeen: &deadline}, {ID: "12D3KooWOld", Name: "Ancien", PairedAt: t0, RevokedAt: &deadline}}}},
	{"revoke_device", &RevokeDevice{ID: "r11", Device: "Pixel"}},
	{"revoke_self", &RevokeSelf{ID: "r13"}},
	{"rename_device", &RenameDevice{ID: "r12", Device: "12D3KooWPhone", Name: "Téléphone"}},
	{"device", &DeviceMsg{ID: "r12", Device: DeviceInfo{ID: "12D3KooWPhone", Name: "Téléphone", PairedAt: t0}}},
}

func TestGolden(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range samples {
		seen[s.msg.MessageType()] = true
		t.Run(s.name, func(t *testing.T) {
			path := filepath.Join("testdata", s.name+".jsonl")
			got, err := Marshal(s.msg)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("fichier de référence absent (go test -update) : %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("encodage différent\n got: %s\nwant: %s", got, want)
			}
			back, err := Unmarshal(bytes.TrimSpace(want))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(back, s.msg) {
				t.Fatalf("décodage différent\n got: %#v\nwant: %#v", back, s.msg)
			}
		})
	}
	// Chaque type connu a au moins un fichier de référence.
	for typ := range decoders {
		if !seen[typ] {
			t.Errorf("type %s sans fichier de référence", typ)
		}
	}
}

func TestUnknownFieldIgnored(t *testing.T) {
	m, err := Unmarshal([]byte(`{"type":"bye","reason":"closed","future":{"a":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := m.(*Bye); !ok || b.Reason != EndClosed {
		t.Fatalf("message inattendu : %#v", m)
	}
}

func TestUnknownType(t *testing.T) {
	m, err := Unmarshal([]byte(`{"type":"teleport","to":"mars"}`))
	if err != nil {
		t.Fatal(err)
	}
	u, ok := m.(*Unknown)
	if !ok || u.Type != "teleport" {
		t.Fatalf("message inattendu : %#v", m)
	}
}

func TestUnmarshalErrors(t *testing.T) {
	for _, line := range []string{`pas du json`, `{"kind":"x"}`, `{"type":"hello","versions":"un"}`} {
		if _, err := Unmarshal([]byte(line)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s : ErrMalformed attendue, obtenu %v", line, err)
		}
	}
}

func TestReaderSkipsBadLines(t *testing.T) {
	in := strings.NewReader("\n{\"type\":\"bye\",\"reason\":\"new\"}\nzzz\n{\"type\":\"get_status\",\"id\":\"x\"}")
	r := NewReader(in)
	m, err := r.Read()
	if err != nil || m.(*Bye).Reason != EndNew {
		t.Fatalf("premier message : %v %v", m, err)
	}
	if _, err := r.Read(); err == nil {
		t.Fatal("ligne illisible acceptée")
	}
	m, err = r.Read()
	if err != nil || m.(*GetStatus).ID != "x" {
		t.Fatalf("dernier message : %v %v", m, err)
	}
}

func TestReaderLineTooLong(t *testing.T) {
	long := `{"type":"bye","reason":"` + strings.Repeat("x", MaxLine) + "\"}\n" + `{"type":"bye","reason":"new"}` + "\n"
	r := NewReader(strings.NewReader(long))
	if _, err := r.Read(); err != ErrLineTooLong {
		t.Fatalf("erreur attendue ErrLineTooLong, obtenu %v", err)
	}
	m, err := r.Read()
	if err != nil || m.(*Bye).Reason != EndNew {
		t.Fatalf("lecture après la ligne trop longue : %v %v", m, err)
	}
}

func TestNegotiate(t *testing.T) {
	if v := Negotiate([]int{1, 2}, []int{2, 3}); v != 2 {
		t.Fatalf("got %d", v)
	}
	if v := Negotiate([]int{1}, []int{5}); v != 0 {
		t.Fatalf("got %d", v)
	}
}

func TestEmptyMessage(t *testing.T) {
	b, err := Marshal(&History{})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"type":"history","events":null}` {
		t.Fatalf("got %s", b)
	}
}

// Le départ d'un adaptateur ne porte que son motif (SPEC 14.2) : un champ
// que le démon ne lirait pas n'a pas sa place dans le contrat.
func TestByeCarriesOnlyReason(t *testing.T) {
	if n := reflect.TypeOf(Bye{}).NumField(); n != 1 {
		t.Fatalf("Bye a %d champs, seul le motif est attendu", n)
	}
}

func TestQuestionnaireCheck(t *testing.T) {
	q := sampleQuestionnaire
	ok := []QuestionAnswer{{Question: 1, Options: []int{0, 2}, Text: "x"}, {Question: 0, Text: "autre"}}
	if err := q.Check(ok, false); err != nil {
		t.Fatal(err)
	}
	if err := q.Check(nil, true); err != nil {
		t.Fatal(err)
	}
	second := QuestionAnswer{Question: 1, Options: []int{0}}
	for name, answers := range map[string][]QuestionAnswer{
		"rien":               nil,
		"question manquante": {second},
		"question en double": {second, second},
		"hors bornes":        {{Question: 2, Text: "x"}, second},
		"choix inconnu":      {{Question: 0, Options: []int{2}}, second},
		"deux choix":         {{Question: 0, Options: []int{0, 1}}, second},
		"choix et texte":     {{Question: 0, Options: []int{0}, Text: "x"}, second},
		"choix répété":       {{Question: 0, Options: []int{0}}, {Question: 1, Options: []int{1, 1}}},
		"texte vide":         {{Question: 0, Text: "  "}, second},
	} {
		if q.Check(answers, false) == nil {
			t.Errorf("%s : réponse acceptée", name)
		}
	}
	if q.Check(ok, true) == nil {
		t.Error("refus avec des réponses accepté")
	}
}

func TestModelMatches(t *testing.T) {
	m := ModelInfo{ID: "acme/large-4", Name: "Grand Modèle", Provider: "acme"}
	for q, want := range map[string]bool{"": true, "LARGE": true, "acme modèle": true, "acme petit": false} {
		if m.Matches(q) != want {
			t.Errorf("%q : %v", q, !want)
		}
	}
}
