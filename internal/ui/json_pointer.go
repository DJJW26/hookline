package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// jsonPointerValue selects source JSON, without re-encoding strings or numbers.
// Only the plain RFC 6901 form is accepted (not URI fragments). Limit pointer
// length/depth so repeatedly scanning nested source remains bounded.
func jsonPointerValue(body []byte, pointer string) (string, error) {
	if !utf8.Valid(body) || !json.Valid(body) {
		return "", errors.New("body is not valid UTF-8 JSON")
	}
	if pointer == "" {
		return string(body), nil
	}
	if len(pointer) > 4096 || !strings.HasPrefix(pointer, "/") || strings.Count(pointer, "/") > 128 {
		return "", errors.New("use a JSON Pointer beginning with / (maximum 4096 bytes and 128 segments)")
	}
	current := body
	for _, encoded := range strings.Split(pointer[1:], "/") {
		var token strings.Builder
		for i := 0; i < len(encoded); i++ {
			if encoded[i] != '~' {
				token.WriteByte(encoded[i])
				continue
			}
			i++
			if i >= len(encoded) || encoded[i] != '0' && encoded[i] != '1' {
				return "", errors.New("invalid JSON Pointer escape: use ~0 for ~ and ~1 for /")
			}
			if encoded[i] == '0' {
				token.WriteByte('~')
			} else {
				token.WriteByte('/')
			}
		}
		var err error
		current, err = jsonPointerChild(current, token.String())
		if err != nil {
			return "", err
		}
	}
	return string(current), nil
}

func jsonPointerChild(body []byte, token string) ([]byte, error) {
	body = bytes.TrimSpace(body)
	decoder := json.NewDecoder(bytes.NewReader(body))
	switch body[0] {
	case '{':
		_, _ = decoder.Token() // The complete body was already validated.
		seen := make(map[string]bool)
		var selected json.RawMessage
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, errors.New("cannot read JSON object")
			}
			name, ok := key.(string)
			if !ok || seen[name] {
				return nil, errors.New("JSON Pointer crosses an object with duplicate keys")
			}
			seen[name] = true
			var value json.RawMessage
			if err := decoder.Decode(&value); err != nil {
				return nil, errors.New("cannot read JSON value")
			}
			if name == token {
				selected = value
			}
		}
		if selected == nil {
			return nil, errors.New("JSON Pointer key does not exist (keys are case sensitive)")
		}
		return selected, nil
	case '[':
		if token == "" || len(token) > 1 && token[0] == '0' || strings.IndexFunc(token, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return nil, errors.New("JSON Pointer array index must be a nonnegative integer without leading zeros")
		}
		index, err := strconv.Atoi(token)
		if err != nil {
			return nil, errors.New("JSON Pointer array index is out of range")
		}
		_, _ = decoder.Token()
		for i := 0; decoder.More(); i++ {
			var value json.RawMessage
			if err := decoder.Decode(&value); err != nil {
				return nil, errors.New("cannot read JSON value")
			}
			if i == index {
				return value, nil
			}
		}
		return nil, errors.New("JSON Pointer array index is out of range")
	default:
		return nil, errors.New("JSON Pointer cannot descend into a scalar value")
	}
}
