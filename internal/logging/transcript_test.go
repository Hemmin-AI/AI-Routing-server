package logging

import "testing"

func TestMergeConversationTranscriptStatelessFullHistory(t *testing.T) {
	r1 := []ConversationMessage{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "hi"},
	}
	r2 := []ConversationMessage{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "hi"},
		{Role: "user", Content: "next"},
		{Role: "assistant", Content: "answer"},
	}
	got := MergeConversationTranscript(MergeConversationTranscript(nil, r1), r2)
	if len(got) != 4 {
		t.Fatalf("expected 4 messages, got %d: %+v", len(got), got)
	}
}

func TestMergeConversationTranscriptStatefulDelta(t *testing.T) {
	base := []ConversationMessage{{Role: "user", Content: "q1"}, {Role: "assistant", Content: "a1"}}
	next := []ConversationMessage{{Role: "user", Content: "q2"}, {Role: "assistant", Content: "a2"}}
	got := MergeConversationTranscript(base, next)
	if len(got) != 4 || got[2].Content != "q2" {
		t.Fatalf("unexpected merged delta: %+v", got)
	}
}
