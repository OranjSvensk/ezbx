// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
)

// What the model is told in place of something the gateway can't pass on, so
// it doesn't answer as if it had seen it.
const (
	noPicture = "[ezbx could not pass on a picture here, so you cannot see it.]"
	noFile    = "[ezbx could not pass on a file or recording here, so you cannot see it.]"
)

// contentPart is one piece of a message in any of the three APIs: text, or a
// picture when image is set.
type contentPart struct {
	text   string
	image  string // an http(s) or data: address
	detail string // OpenAI's low, high or auto; empty when not given
}

// contentBlock holds the fields that carry text and pictures in Anthropic's
// Messages, OpenAI's Responses and OpenAI's chat API.
type contentBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Source   json.RawMessage `json:"source,omitempty"`    // Messages
	ImageURL json.RawMessage `json:"image_url,omitempty"` // an address in Responses, an object in chat
	Detail   string          `json:"detail,omitempty"`    // Responses
}

// part reads a block. ok is false when it holds nothing for the model to
// read, such as an empty text or an earlier turn's thinking.
func (b contentBlock) part() (p contentPart, ok bool) {
	switch b.Type {
	case "image", "input_image", "image_url":
		p = b.picture()
		if p.image == "" {
			p = contentPart{text: noPicture}
		}
		return p, true
	case "document", "file", "input_file", "input_audio":
		return contentPart{text: noFile}, true
	}
	return contentPart{text: b.Text}, b.Text != ""
}

// picture reads a picture block. image is empty when the block has no address
// or data, as with a file ID that only the original service knows.
func (b contentBlock) picture() contentPart {
	if b.Type == "image" {
		var src struct {
			Type      string `json:"type"`
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
			URL       string `json:"url"`
		}
		_ = json.Unmarshal(b.Source, &src)
		switch {
		case src.Type == "base64" && src.MediaType != "" && src.Data != "":
			return contentPart{image: "data:" + src.MediaType + ";base64," + src.Data}
		case src.Type == "url":
			return contentPart{image: src.URL}
		}
		return contentPart{}
	}
	var address string
	if json.Unmarshal(b.ImageURL, &address) == nil {
		return contentPart{image: address, detail: b.Detail}
	}
	var obj struct {
		URL    string `json:"url"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(b.ImageURL, &obj)
	return contentPart{image: obj.URL, detail: obj.Detail}
}

// contentParts reads a message's content, a string or a list of blocks, in
// order.
func contentParts(raw json.RawMessage) []contentPart {
	if len(raw) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []contentPart{{text: s}}
	}
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return []contentPart{{text: string(raw)}}
	}
	var parts []contentPart
	for _, b := range blocks {
		if p, ok := b.part(); ok {
			parts = append(parts, p)
		}
	}
	return parts
}

// extractText reads content for a place that takes only text. A picture
// becomes a note saying it is missing.
func extractText(raw json.RawMessage) string {
	return joinText(contentParts(raw))
}

func joinText(parts []contentPart) string {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = p.text
		if p.image != "" {
			texts[i] = noPicture
		}
	}
	return strings.Join(texts, "\n")
}

func pictures(parts []contentPart) []contentPart {
	var pics []contentPart
	for _, p := range parts {
		if p.image != "" {
			pics = append(pics, p)
		}
	}
	return pics
}

// chatContent is parts as the content of a chat message. It stays a plain
// string unless a user message has pictures: servers that take only text
// refuse a list, and OpenAI's API takes pictures from the user only.
func chatContent(role string, parts []contentPart) any {
	if role != "user" || len(pictures(parts)) == 0 {
		return joinText(parts)
	}
	list := make([]map[string]any, 0, len(parts))
	for _, p := range parts {
		if p.image == "" {
			list = append(list, map[string]any{"type": "text", "text": p.text})
			continue
		}
		img := map[string]any{"url": p.image}
		switch p.detail {
		case "low", "high", "auto":
			img["detail"] = p.detail
		}
		list = append(list, map[string]any{"type": "image_url", "image_url": img})
	}
	return list
}

// chatToolResult is a tool's result as a chat tool message. Those hold only
// text in OpenAI's API, so the pictures come back separately, labelled, for a
// user message after the turn's last tool result. The tool message says where
// they went.
func chatToolResult(callID string, raw json.RawMessage) (msg map[string]any, pics []contentPart) {
	var texts []contentPart
	parts := contentParts(raw)
	for _, p := range parts {
		if p.image == "" {
			texts = append(texts, p)
		}
	}
	if found := pictures(parts); len(found) > 0 {
		texts = append(texts, contentPart{text: fmt.Sprintf("[Pictures in this result: %d. They are in the next user message.]", len(found))})
		pics = append([]contentPart{{text: fmt.Sprintf("[Pictures from the result of tool call %s:]", callID)}}, found...)
	}
	return map[string]any{
		"role":         "tool",
		"tool_call_id": callID,
		"content":      joinText(texts),
	}, pics
}

// anthropicBlocks is parts as Messages content blocks. Text without pictures
// is one block.
func anthropicBlocks(parts []contentPart) []map[string]any {
	if len(pictures(parts)) == 0 {
		if text := joinText(parts); text != "" {
			return []map[string]any{{"type": "text", "text": text}}
		}
		return nil
	}
	var blocks []map[string]any
	for _, p := range parts {
		if p.image != "" {
			if src := anthropicSource(p.image); src != nil {
				blocks = append(blocks, map[string]any{"type": "image", "source": src})
				continue
			}
			p.text = noPicture
		}
		if p.text != "" { // the Messages API refuses an empty text block
			blocks = append(blocks, map[string]any{"type": "text", "text": p.text})
		}
	}
	return blocks
}

// anthropicSource is a picture's address as a Messages image source, or nil
// when it is neither a web address nor base64 data.
func anthropicSource(address string) map[string]any {
	if strings.HasPrefix(address, "https://") || strings.HasPrefix(address, "http://") {
		return map[string]any{"type": "url", "url": address}
	}
	rest, isData := strings.CutPrefix(address, "data:")
	meta, data, _ := strings.Cut(rest, ",")
	mediaType, isBase64 := strings.CutSuffix(meta, ";base64")
	mediaType, _, _ = strings.Cut(mediaType, ";")
	if !isData || !isBase64 || mediaType == "" || data == "" {
		return nil
	}
	return map[string]any{"type": "base64", "media_type": mediaType, "data": data}
}
