// Package dotenv loads a small .env file for local development. Existing
// environment variables always win, so deployment platforms keep control.
package dotenv

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Load reads path if it exists and exports KEY=VALUE pairs that are not
// already present in the process environment. A missing file is not an error.
func Load(path string) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		key, value, ok, err := parseLine(scanner.Text())
		if err != nil {
			return fmt.Errorf("%s:%d: %w", path, lineNumber, err)
		}
		if !ok {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("%s:%d: %w", path, lineNumber, err)
		}
	}
	return scanner.Err()
}

func parseLine(line string) (key, value string, ok bool, err error) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", "", false, nil
	}
	if strings.HasPrefix(trimmed, "export") && len(trimmed) > len("export") && (trimmed[len("export")] == ' ' || trimmed[len("export")] == '\t') {
		trimmed = strings.TrimSpace(trimmed[len("export"):])
	}
	rawKey, rawValue, found := strings.Cut(trimmed, "=")
	if !found {
		return "", "", false, errors.New("se esperaba KEY=VALUE")
	}
	key = strings.TrimSpace(rawKey)
	if !validKey(key) {
		return "", "", false, fmt.Errorf("nombre de variable inválido %q", key)
	}
	value = strings.TrimSpace(rawValue)
	if value == "" {
		return key, "", true, nil
	}

	if value[0] == '"' || value[0] == '\'' {
		quote := value[0]
		end := -1
		for i := 1; i < len(value); i++ {
			if quote == '"' && value[i] == '\\' {
				i++
				continue
			}
			if value[i] == quote {
				end = i
				break
			}
		}
		if end > 0 {
			rest := strings.TrimSpace(value[end+1:])
			if rest == "" || strings.HasPrefix(rest, "#") {
				if quote == '"' {
					if unquoted, unquoteErr := strconv.Unquote(value[:end+1]); unquoteErr == nil {
						return key, unquoted, true, nil
					}
				}
				return key, value[1:end], true, nil
			}
		}
	}
	if index := strings.Index(value, " #"); index >= 0 {
		value = strings.TrimSpace(value[:index])
	}
	return key, value, true, nil
}

func validKey(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r == '_':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}
