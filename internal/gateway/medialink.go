// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime"
	"strings"
)

// Some model servers fetch a picture, recording or video given as a web
// address. They run outside the box, so that would get around its network
// mode: data can leave in the address, and the server may reach local
// addresses the proxy refuses. The gateway therefore only passes on media sent
// inside the request.

const reasonMediaLink = "media_link"

var (
	errMediaLink = errors.New("media given as a link")
	errNotJSON   = errors.New("request body is not JSON")
)

// mediaKeys are the fields model servers read media from: an address or data
// as a string, or an object with it in url or data.
var mediaKeys = []string{
	"image_url", "video_url", "audio_url", "file_url",
	"input_image", "input_video", "input_audio",
	"image", "video", "audio",
}

// checkMedia refuses a request body with media given as a link. It also
// refuses a body it can't read, because a model server might still read it.
func checkMedia(contentType string, body []byte) error {
	if len(body) == 0 {
		return nil
	}
	// File uploads, such as a recording to transcribe. JSON never starts
	// with "--", so JSON labelled as an upload is still checked.
	if kind, _, _ := mime.ParseMediaType(contentType); kind == "multipart/form-data" && bytes.HasPrefix(body, []byte("--")) {
		return nil
	}
	if !json.Valid(body) {
		return errNotJSON
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	found, _, err := findMediaLink(dec, "", "")
	switch {
	case err != nil:
		return errNotJSON
	case found:
		return errMediaLink
	}
	return nil
}

// findMediaLink reads the next JSON value, which is the field key of an object
// that is itself the field parent. A list's items count as the list's own
// field. It reads every field, repeated ones too, because programs differ in
// which copy they use.
func findMediaLink(dec *json.Decoder, parent, key string) (found, isObject bool, err error) {
	tok, err := dec.Token()
	if err != nil {
		return false, false, err
	}
	switch tok := tok.(type) {
	case string:
		return holdsMedia(parent, key) && isLink(tok), false, nil
	case json.Delim:
		if tok == '[' {
			for dec.More() {
				bad, _, err := findMediaLink(dec, parent, key)
				if err != nil {
					return false, false, err
				}
				found = found || bad
			}
			_, err = dec.Token()
			return found, false, err
		}
		// What the model gave a tool may well be a link, and no server
		// fetches it: it is a tool_use block's input, always an object. (In
		// the Responses API, input is the conversation, and never an object.)
		var toolUse, inInput bool
		for dec.More() {
			name, err := dec.Token()
			if err != nil {
				return false, false, err
			}
			field := name.(string)
			if field == "type" {
				var kind any
				if err := dec.Decode(&kind); err != nil {
					return false, false, err
				}
				s, _ := kind.(string)
				toolUse = toolUse || strings.HasSuffix(s, "tool_use")
				continue
			}
			bad, object, err := findMediaLink(dec, key, field)
			if err != nil {
				return false, false, err
			}
			if field == "input" && object {
				inInput = inInput || bad
			} else {
				found = found || bad
			}
		}
		_, err = dec.Token()
		return found || inInput && !toolUse, true, err
	}
	return false, false, nil
}

// holdsMedia reports whether a string in this place is an address or data a
// model server may load. Names match in any case, as Go's own JSON does.
func holdsMedia(parent, key string) bool {
	if isMediaKey(key) {
		return true
	}
	if strings.EqualFold(key, "url") {
		return isMediaKey(parent) || strings.EqualFold(parent, "source") // source: Messages
	}
	return strings.EqualFold(key, "data") && isMediaKey(parent)
}

func isMediaKey(key string) bool {
	for _, k := range mediaKeys {
		if strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

// isLink reports whether s is anything but a data: address or plain base64.
// Base64 has no ":" or ".", which every link needs, except a bare
// "http..." some servers would still try to fetch.
func isLink(s string) bool {
	if len(s) >= 5 && strings.EqualFold(s[:5], "data:") {
		return false
	}
	if len(s) >= 4 && strings.EqualFold(s[:4], "http") {
		return true
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("+/-_=\r\n\t ", c) >= 0:
		default:
			return true
		}
	}
	return false
}
