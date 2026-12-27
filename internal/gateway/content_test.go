// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const pngURL = "data:image/png;base64,iVBORw0KGgo="

// checkMessages compares the messages of a translated request with want, as
// JSON, so a string content and a list content are never mixed up.
func checkMessages(t *testing.T, req map[string]any, want string) {
	t.Helper()
	b, err := json.Marshal(req["messages"])
	if err != nil {
		t.Fatal(err)
	}
	var got, exp any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &exp); err != nil {
		t.Fatalf("bad want: %v", err)
	}
	if !reflect.DeepEqual(got, exp) {
		t.Errorf("messages:\n got %s\nwant %s", b, want)
	}
}

func TestMessagesPicturesToChat(t *testing.T) {
	const b64 = `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}`
	const b64Part = `{"type":"image_url","image_url":{"url":"` + pngURL + `"}}`
	for _, tc := range []struct{ name, messages, want string }{
		{"text and pictures keep their order",
			`[{"role":"user","content":[{"type":"text","text":"first"},` + b64 + `,{"type":"text","text":"then"},{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}},{"type":"text","text":"what are they?"}]}]`,
			`[{"role":"user","content":[{"type":"text","text":"first"},` + b64Part + `,{"type":"text","text":"then"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}},{"type":"text","text":"what are they?"}]}]`},
		{"a picture alone",
			`[{"role":"user","content":[` + b64 + `]}]`,
			`[{"role":"user","content":[` + b64Part + `]}]`},
		{"text alone stays a string",
			`[{"role":"user","content":"plain"},{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}]`,
			`[{"role":"user","content":"plain"},{"role":"user","content":"a\nb"}]`},
		{"a picture that can't be passed on is noted",
			`[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image","source":{"type":"file","file_id":"file_1"}},{"type":"image"}]}]`,
			`[{"role":"user","content":"look\n` + noPicture + `\n` + noPicture + `"}]`},
		{"a document is noted",
			`[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERg=="}},{"type":"text","text":"sum it up"}]}]`,
			`[{"role":"user","content":"` + noFile + `\nsum it up"}]`},
		{"earlier thinking is still left out",
			`[{"role":"assistant","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"ok"}]}]`,
			`[{"role":"assistant","content":"ok"}]`},
		{"pictures from tools follow the last tool result",
			`[{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"shot.png"},` + b64 + `]},
				{"type":"tool_result","tool_use_id":"t2","content":"done"},
				{"type":"tool_result","tool_use_id":"t3","content":[` + b64 + `]}]}]`,
			`[{"role":"tool","tool_call_id":"t1","content":"shot.png\n[Pictures in this result: 1. They are in the next user message.]"},
			  {"role":"tool","tool_call_id":"t2","content":"done"},
			  {"role":"tool","tool_call_id":"t3","content":"[Pictures in this result: 1. They are in the next user message.]"},
			  {"role":"user","content":[{"type":"text","text":"[Pictures from the result of tool call t1:]"},` + b64Part + `,{"type":"text","text":"[Pictures from the result of tool call t3:]"},` + b64Part + `]}]`},
		{"a tool picture that can't be passed on is noted",
			`[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"image","source":{"type":"file","file_id":"file_1"}}]}]}]`,
			`[{"role":"tool","tool_call_id":"t1","content":"` + noPicture + `"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req anthropicRequest
			if err := json.Unmarshal([]byte(`{"messages":`+tc.messages+`}`), &req); err != nil {
				t.Fatal(err)
			}
			checkMessages(t, anthropicToChat(req), tc.want)
		})
	}
}

func TestResponsesPicturesToChat(t *testing.T) {
	const img = `{"type":"input_image","image_url":"` + pngURL + `"}`
	const part = `{"type":"image_url","image_url":{"url":"` + pngURL + `"}}`
	const call = `{"role":"assistant","content":"","tool_calls":[{"id":"c2","type":"function","function":{"name":"view","arguments":"{}"}}]}`
	for _, tc := range []struct{ name, input, want string }{
		{"text and pictures keep their order",
			`[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"` + pngURL + `","detail":"high"},{"type":"input_text","text":"what is it?"},{"type":"input_image","image_url":"https://example.com/a.png","detail":"original"}]}]`,
			`[{"role":"user","content":[{"type":"image_url","image_url":{"url":"` + pngURL + `","detail":"high"}},{"type":"text","text":"what is it?"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]`},
		{"text alone stays a string",
			`[{"role":"user","content":[{"type":"input_text","text":"a"},{"type":"input_text","text":"b"}]}]`,
			`[{"role":"user","content":"a\nb"}]`},
		{"a file ID and a file are noted",
			`[{"role":"user","content":[{"type":"input_image","file_id":"file_1"},{"type":"input_file","file_id":"file_2"}]}]`,
			`[{"role":"user","content":"` + noPicture + `\n` + noFile + `"}]`},
		{"a picture outside a user message is noted",
			`[{"role":"developer","content":[{"type":"input_text","text":"rules"},` + img + `]}]`,
			`[{"role":"system","content":"rules\n` + noPicture + `"}]`},
		{"pictures from tools follow each run of results",
			`[{"type":"function_call_output","call_id":"c0","output":[` + img + `]},
			  {"type":"function_call_output","call_id":"c1","output":"done"},
			  {"type":"function_call","call_id":"c2","name":"view","arguments":"{}"},
			  {"type":"function_call_output","call_id":"c2","output":[{"type":"input_text","text":"here"},` + img + `]}]`,
			`[{"role":"tool","tool_call_id":"c0","content":"[Pictures in this result: 1. They are in the next user message.]"},
			  {"role":"tool","tool_call_id":"c1","content":"done"},
			  {"role":"user","content":[{"type":"text","text":"[Pictures from the result of tool call c0:]"},` + part + `]},
			  ` + call + `,
			  {"role":"tool","tool_call_id":"c2","content":"here\n[Pictures in this result: 1. They are in the next user message.]"},
			  {"role":"user","content":[{"type":"text","text":"[Pictures from the result of tool call c2:]"},` + part + `]}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkMessages(t, responsesToChat(responsesRequest{Input: json.RawMessage(tc.input)}), tc.want)
		})
	}
}

func TestChatPicturesToMessages(t *testing.T) {
	const img = `{"type":"image_url","image_url":{"url":"` + pngURL + `","detail":"low"}}`
	const block = `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}`
	for _, tc := range []struct{ name, messages, want string }{
		{"text and pictures keep their order",
			`[{"role":"user","content":[{"type":"text","text":"first"},` + img + `,{"type":"text","text":""},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}},{"type":"text","text":"last"}]}]`,
			`[{"role":"user","content":[{"type":"text","text":"first"},` + block + `,{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}},{"type":"text","text":"last"}]}]`},
		{"text alone stays one block",
			`[{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}]`,
			`[{"role":"user","content":[{"type":"text","text":"a\nb"}]}]`},
		{"an address Messages can't take is noted",
			`[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/svg+xml,<svg/>"}},{"type":"image_url","image_url":{"url":"ftp://example.com/a.png"}}]}]`,
			`[{"role":"user","content":[{"type":"text","text":"` + noPicture + `"},{"type":"text","text":"` + noPicture + `"}]}]`},
		{"a recording is noted",
			`[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}}]}]`,
			`[{"role":"user","content":[{"type":"text","text":"` + noFile + `"}]}]`},
		{"a tool result keeps its pictures",
			`[{"role":"tool","tool_call_id":"c1","content":[{"type":"text","text":"shot"},` + img + `]},{"role":"tool","tool_call_id":"c2","content":"done"}]`,
			`[{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":[{"type":"text","text":"shot"},` + block + `]},{"type":"tool_result","tool_use_id":"c2","content":"done"}]}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req chatRequest
			if err := json.Unmarshal([]byte(`{"messages":`+tc.messages+`}`), &req); err != nil {
				t.Fatal(err)
			}
			checkMessages(t, chatToAnthropic(req), tc.want)
		})
	}

	t.Run("a picture in the system prompt is noted", func(t *testing.T) {
		out := chatToAnthropic(chatRequest{Messages: []chatMsg{{Role: "system", Content: json.RawMessage(`[{"type":"text","text":"rules"},` + img + `]`)}}})
		if out["system"] != "rules\n"+noPicture {
			t.Errorf("system = %q", out["system"])
		}
	})
}

// A picture sent to each translated route reaches the model server.
func TestPicturesReachTheModelServer(t *testing.T) {
	var path, body string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(b)
		if path == "/v1/messages" {
			_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"473"}],"stop_reason":"end_turn"}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"473"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(up.Close)
	_, openai := start(t, up.URL, "", nil)
	_, anthropic := startAnthropic(t, up.URL, "", nil)

	const chatPart = `"image_url":{"url":"` + pngURL + `"}`
	const block = `"source":{"data":"iVBORw0KGgo=","media_type":"image/png","type":"base64"}`
	const responses = `{"model":"m","input":[{"role":"user","content":[{"type":"input_image","image_url":"` + pngURL + `"}]}]}`
	for _, tc := range []struct{ name, url, body, wantPath, want string }{
		{"messages to chat", openai.URL + "/v1/messages", `{"model":"m","max_tokens":9,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`, "/v1/chat/completions", chatPart},
		{"responses to chat", openai.URL + "/v1/responses", responses, "/v1/chat/completions", chatPart},
		{"chat to messages", anthropic.URL + "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":[{"type":"image_url",` + chatPart + `}]}]}`, "/v1/messages", block},
		{"responses to messages", anthropic.URL + "/v1/responses", responses, "/v1/messages", block},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := post(t, tc.url, tc.body)
			defer resp.Body.Close()
			reply, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK || !strings.Contains(string(reply), "473") {
				t.Fatalf("reply %d: %s", resp.StatusCode, reply)
			}
			if path != tc.wantPath || !strings.Contains(body, tc.want) {
				t.Errorf("server saw %s: %s", path, body)
			}
		})
	}
}
