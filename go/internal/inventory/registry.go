package inventory

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"
)

// ReadSupported reads the newline-delimited supported operation registry and
// combines it with IDs supplied as command-line flags. Blank lines and lines
// beginning with # are ignored.
func ReadSupported(path string, flagIDs []string) ([]string, error) {
	ids := make(map[string]struct{}, len(flagIDs))
	for _, id := range flagIDs {
		id = strings.TrimSpace(id)
		if err := ValidateID(id); err != nil {
			return nil, fmt.Errorf("supported flag: %w", err)
		}
		ids[id] = struct{}{}
	}

	if path != "" {
		file, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("open supported registry %q: %w", path, err)
		}
		defer file.Close()
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		lineNumber := 0
		for scanner.Scan() {
			lineNumber++
			id := strings.TrimSpace(scanner.Text())
			if id == "" || strings.HasPrefix(id, "#") {
				continue
			}
			if err := ValidateID(id); err != nil {
				return nil, fmt.Errorf("supported registry %q line %d: %w", path, lineNumber, err)
			}
			ids[id] = struct{}{}
		}
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("read supported registry %q: %w", path, err)
		}
	}

	result := make([]string, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	sort.Strings(result)
	return result, nil
}
