package search

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode"
)

// maxSnippet is the longest title or snippet, in characters.
const maxSnippet = 500

// clean collapses the white space of a string and cuts it to maxSnippet characters. It returns ""
// for anything that is not a string.
func clean(value any) string {
	text, ok := value.(string)
	if !ok {
		return ""
	}
	// Python's str.split() also splits at the separators U+001C to U+001F.
	line := strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
	}), " ")
	if runes := []rune(line); len(runes) > maxSnippet {
		return string(runes[:maxSnippet]) + "…"
	}
	return line
}

// Format turns the JSON answer of the engine into the text for the agent: the direct answers, the
// infoboxes, then at most limit results, each as a numbered title, URL and snippet.
func Format(body []byte, limit int) (string, error) {
	var answer map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&answer); err != nil || decoder.More() {
		return "", errors.New("the search engine returned an invalid response")
	}
	found, ok := answer["results"].([]any)
	if !ok {
		return "", errors.New("the search engine returned an invalid response")
	}
	var blocks []string
	// Answers are strings in older SearXNG versions and objects in newer ones.
	list, _ := answer["answers"].([]any)
	for _, item := range list {
		if object, ok := item.(map[string]any); ok {
			item = object["answer"]
		}
		if text := clean(item); text != "" {
			blocks = append(blocks, text)
		}
	}
	list, _ = answer["infoboxes"].([]any)
	for _, item := range list {
		box, ok := item.(map[string]any)
		if !ok {
			continue
		}
		content := clean(box["content"])
		if content == "" {
			continue
		}
		if title := clean(box["infobox"]); title != "" {
			content = title + ": " + content
		}
		blocks = append(blocks, content)
	}
	rank := 0
	for _, item := range found {
		if rank >= limit {
			break
		}
		object, ok := item.(map[string]any)
		if !ok {
			continue
		}
		address, _ := object["url"].(string)
		if address == "" {
			continue
		}
		rank++
		title, snippet := clean(object["title"]), clean(object["content"])
		if title == "" {
			title = address
		}
		lines := []string{strconv.Itoa(rank) + ". " + title, "   " + address}
		if snippet != "" {
			lines = append(lines, "   "+snippet)
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	if len(blocks) > 0 {
		return strings.Join(blocks, "\n\n"), nil
	}
	var silent []string
	pairs, _ := answer["unresponsive_engines"].([]any)
	for _, item := range pairs {
		pair, ok := item.([]any)
		if !ok || len(pair) == 0 {
			continue
		}
		parts := make([]string, len(pair))
		for i, part := range pair {
			parts[i] = pyStr(part)
		}
		silent = append(silent, strings.Join(parts, ": "))
	}
	if len(silent) > 0 {
		return "No results found. Engines that failed: " + strings.Join(silent, "; "), nil
	}
	return "No results found", nil
}

// pyStr renders a JSON value as Python's str() would.
func pyStr(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case nil:
		return "None"
	case bool:
		if v {
			return "True"
		}
		return "False"
	case json.Number:
		return v.String()
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}
