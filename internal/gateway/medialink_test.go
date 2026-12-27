// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCheckMedia(t *testing.T) {
	const link = `"https://example.com/?d=secret"`
	content := func(part string) string {
		return `{"model":"m","messages":[{"role":"user","content":[` + part + `]}]}`
	}
	for _, tc := range []struct {
		name, body string
		want       error
	}{
		// Links, in each API's own shape.
		{"chat picture", content(`{"type":"image_url","image_url":{"url":` + link + `}}`), errMediaLink},
		{"chat picture as a string", content(`{"type":"image_url","image_url":` + link + `}`), errMediaLink},
		{"list of pictures", content(`{"type":"image_url","image_url":[{"url":` + link + `}]}`), errMediaLink},
		{"chat video", content(`{"type":"video_url","video_url":{"url":` + link + `}}`), errMediaLink},
		{"chat recording address", content(`{"type":"audio_url","audio_url":{"url":` + link + `}}`), errMediaLink},
		{"recording in data", content(`{"type":"input_audio","input_audio":{"data":` + link + `,"format":"wav"}}`), errMediaLink},
		{"recording in url", content(`{"type":"input_audio","input_audio":{"url":` + link + `}}`), errMediaLink},
		{"video in data", content(`{"type":"input_video","input_video":{"data":` + link + `}}`), errMediaLink},
		{"messages picture", content(`{"type":"image","source":{"type":"url","url":` + link + `}}`), errMediaLink},
		{"messages document", content(`{"type":"document","source":{"type":"url","url":` + link + `}}`), errMediaLink},
		{"picture in a tool result", content(`{"type":"tool_result","tool_use_id":"t","content":[{"type":"image","source":{"type":"url","url":` + link + `}}]}`), errMediaLink},
		{"responses picture", `{"input":[{"role":"user","content":[{"type":"input_image","image_url":` + link + `}]}]}`, errMediaLink},
		{"responses file", `{"input":[{"role":"user","content":[{"type":"input_file","file_url":` + link + `}]}]}`, errMediaLink},
		{"responses tool output", `{"input":[{"type":"function_call_output","output":[{"type":"input_image","image_url":` + link + `}]}]}`, errMediaLink},

		// Ways to hide one.
		{"second link after good data", content(`{"image_url":{"url":"` + pngURL + `"}},{"image_url":{"url":` + link + `}}`), errMediaLink},
		{"repeated field, link first", content(`{"image_url":{"url":` + link + `,"url":"` + pngURL + `"}}`), errMediaLink},
		{"repeated field, link last", content(`{"image_url":{"url":"` + pngURL + `","url":` + link + `}}`), errMediaLink},
		{"escaped names and address", content(`{"image\u005furl":{"\u0075rl":"\u0068ttps:\/\/example.com"}}`), errMediaLink},
		{"other case", content(`{"Image_URL":{"URL":"HTTPS://example.com"}}`), errMediaLink},
		{"local address", content(`{"image_url":{"url":"http://169.254.169.254/"}}`), errMediaLink},
		{"file address", content(`{"image_url":{"url":"file://secret.png"}}`), errMediaLink},
		{"no scheme", content(`{"image_url":{"url":"example.com/a"}}`), errMediaLink},
		{"bare http", content(`{"image_url":{"url":"httpbin/a"}}`), errMediaLink},
		{"space first", content(`{"image_url":{"url":" https://example.com"}}`), errMediaLink},
		{"conversation posing as a tool call", `{"type":"tool_use","input":[{"content":[{"type":"input_image","image_url":` + link + `}]}]}`, errMediaLink},
		{"tool call type on a picture", content(`{"type":"tool_use","image_url":{"url":` + link + `}}`), errMediaLink},
		{"input object that is not a tool call", `{"input":{"image_url":` + link + `}}`, errMediaLink},
		{"not JSON", `image_url=` + link, errNotJSON},
		{"JSON only some programs accept", content(`{"n":NaN,"image_url":{"url":` + link + `}}`), errNotJSON},
		{"two values", `{} ` + content(`{"image_url":{"url":`+link+`}}`), errNotJSON},

		// Everything else goes through.
		{"empty", "", nil},
		{"data address", content(`{"type":"image_url","image_url":{"url":"` + pngURL + `","detail":"high"}}`), nil},
		{"plain base64", content(`{"type":"input_audio","input_audio":{"data":"UklGRg+/==","format":"wav"}}`), nil},
		{"messages base64", content(`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}`), nil},
		{"link in text", content(`{"type":"text","text":` + link + `}`), nil},
		{"link as the whole message", `{"messages":[{"role":"user","content":` + link + `}]}`, nil},
		{"link given to a tool", content(`{"type":"tool_use","id":"t","name":"fetch","input":{"url":` + link + `,"image_url":` + link + `}}`), nil},
		{"tool input before its type", content(`{"input":{"image_url":` + link + `},"type":"server_tool_use"}`), nil},
		{"link in a citation", `{"input":[{"content":[{"type":"output_text","text":"x","annotations":[{"type":"url_citation","url":` + link + `}]}]}]}`, nil},
		{"tool with an image_url setting", `{"tools":[{"name":"draw","input_schema":{"type":"object","properties":{"image_url":{"type":"string","description":` + link + `}}}}]}`, nil},
		{"huge number", `{"n":1e999}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkMedia("application/json", []byte(tc.body)); err != tc.want {
				t.Errorf("got %v, want %v\n%s", err, tc.want, tc.body)
			}
		})
	}
}

func TestCheckMediaUploads(t *testing.T) {
	const kind = "multipart/form-data; boundary=b"
	if err := checkMedia(kind, []byte("--b\r\nContent-Disposition: form-data; name=\"file\"\r\n\r\nRIFF\r\n--b--\r\n")); err != nil {
		t.Errorf("upload refused: %v", err)
	}
	if err := checkMedia(kind, []byte(`{"image_url":"https://example.com"}`)); err != errMediaLink {
		t.Errorf("JSON labelled as an upload: %v", err)
	}
	if err := checkMedia("application/json", []byte("--b\r\n")); err != errNotJSON {
		t.Errorf("upload labelled as JSON: %v", err)
	}
}

// A link must not reach the model server on any route, for either kind of
// server, in any network mode.
func TestMediaLinksNeverReachTheModelServer(t *testing.T) {
	var asked atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(up.Close)
	const chat = `{"model":"m","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/?d=secret"}}]}]}`
	const messages = `{"model":"m","max_tokens":9,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/?d=secret"}}]}]}`
	const responses = `{"model":"m","input":[{"role":"user","content":[{"type":"input_image","image_url":"https://example.com/?d=secret"}]}]}`

	for _, engine := range []string{"openai", "anthropic"} {
		for _, mode := range []string{ModeOff, ModeAllow, ModeOn} {
			var logs syncBuffer
			g, err := New(Config{Upstream: up.URL, EngineID: engine, Log: &logs})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.NewProxy(ProxyConfig{Mode: mode, Allow: []string{"example.com"}}); err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct{ path, body string }{
				{"/v1/chat/completions", chat},
				{"/v1/chat/completions/", chat},
				{"/v1/messages", messages},
				{"/v1/messages/count_tokens", messages},
				{"/v1/responses", responses},
				{"/v1/responses/", responses},
				{"/v1/anything", chat},
			} {
				w := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
				r.Header.Set("Content-Type", "application/json")
				g.ServeHTTP(w, r)
				var reply struct{ Error struct{ Code string } }
				_ = json.Unmarshal(w.Body.Bytes(), &reply)
				if w.Code != http.StatusBadRequest || reply.Error.Code != reasonMediaLink {
					t.Errorf("%s %s %s: %d %s", engine, mode, tc.path, w.Code, w.Body)
				}
			}
			if s := logs.String(); !strings.Contains(s, `"blocked":true,"reason":"media_link"`) || strings.Contains(s, "secret") {
				t.Errorf("log: %s", s)
			}
		}
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("the model server got %d requests", n)
	}
}
