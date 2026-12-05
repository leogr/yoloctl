//go:build ignore

// Host-image-probe runs in a Linux box with no interpreter dependencies.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

func imagePath(input *bufio.Reader) (string, error) {
	var marker [5]byte
	if _, err := io.ReadFull(input, marker[:]); err != nil || string(marker[:]) != "[200~" {
		return "", fmt.Errorf("expected bracketed paste start, got %q: %v", marker, err)
	}
	word, err := input.ReadString('\x1b')
	if err != nil {
		return "", err
	}
	if _, err := io.ReadFull(input, marker[:]); err != nil || string(marker[:]) != "[201~" {
		return "", fmt.Errorf("expected bracketed paste end, got %q: %v", marker, err)
	}
	value := strings.TrimSuffix(word, "\x1b")
	if quoted, ok := strings.CutPrefix(value, "'"); ok {
		quoted, ok = strings.CutSuffix(quoted, "'")
		if !ok {
			return "", fmt.Errorf("incomplete quoted path %q", value)
		}
		value = strings.ReplaceAll(quoted, "'\"'\"'", "'")
	}
	return value, nil
}

func run(audit, token string) error {
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(fd, state) }()
	defer fmt.Print("\x1b[?2004l")
	file, err := os.OpenFile(audit, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	records := json.NewEncoder(file)
	fmt.Printf("\x1b[?2004hHOST_READY_%s\r\n", token)
	if err := records.Encode(map[string]string{"event": "ready"}); err != nil {
		return err
	}
	input := bufio.NewReader(os.Stdin)
	for {
		key, err := input.ReadByte()
		if err != nil {
			return err
		}
		event := map[string]string{}
		switch key {
		case '\x1b':
			path, err := imagePath(input)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			event["event"], event["path"], event["sha256"] = "image", path, fmt.Sprintf("%x", sha256.Sum256(data))
		case '\x16':
			event["event"] = "ctrl-v"
		case 'q':
			return nil
		default:
			return fmt.Errorf("unexpected terminal input %q", key)
		}
		if err := records.Encode(event); err != nil {
			return err
		}
	}
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "expected audit path and ready token")
		os.Exit(1)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
