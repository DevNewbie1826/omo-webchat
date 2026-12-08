package main

import (
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

func TestProviderFramesParseWithTypedFields(t *testing.T) {
	answer, err := wscontract.ParseClientFrame([]byte(`{"type":"provider.answer","requestId":"prompt-1","value":"secret"}`))
	if err != nil {
		t.Fatalf("provider answer parse: %v", err)
	}
	if frame, ok := answer.(*wscontract.ProviderAnswerFrame); !ok ||
		frame.RequestID != "prompt-1" || frame.Value != "secret" {
		t.Fatalf("provider answer = %#v", answer)
	}

	prompt, err := wscontract.ParseServerFrame([]byte(`{"type":"provider.prompt","provider":"openai","requestId":"prompt-1","kind":"select","message":"Choose account","options":["work","personal"]}`))
	if err != nil {
		t.Fatalf("provider prompt parse: %v", err)
	}
	if frame, ok := prompt.(*wscontract.ProviderPromptFrame); !ok ||
		frame.Provider != "openai" || frame.RequestID != "prompt-1" ||
		frame.Kind != "select" || frame.Message != "Choose account" ||
		len(frame.Options) != 2 || frame.Options[0] != "work" {
		t.Fatalf("provider prompt = %#v", prompt)
	}

	login, err := wscontract.ParseServerFrame([]byte(`{"type":"provider.login","provider":"openai","success":true}`))
	if err != nil {
		t.Fatalf("provider login parse: %v", err)
	}
	if frame, ok := login.(*wscontract.ProviderLoginFrame); !ok ||
		frame.Provider != "openai" || !frame.Success {
		t.Fatalf("provider login = %#v", login)
	}
}
