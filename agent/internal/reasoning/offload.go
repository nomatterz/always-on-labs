package reasoning

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
)

const (
	readResult   = agentPrefix + "_read_result"
	previewBytes = 2000
	lineBytes    = 400      // longer lines are cut
	maxFields    = 40       // that the model is told about
	maxFlat      = 32 << 20 // bytes, as deeply nested JSON grows a lot when it is flat
)

// offloaded saves the tool results of a task that are too large for the model, which
// gets a preview instead and reads the parts it needs. We do not control what MCP
// servers return, and the model is sent every result again at each step.
type offloaded struct {
	limit int    // in bytes
	dir   string // has a file for each result, named by its id

	mu    sync.Mutex // the model can call tools in parallel
	saved int
}

func (o *offloaded) path(id int) string { return filepath.Join(o.dir, strconv.Itoa(id)) }

// after is an llmagent.AfterToolCallback. What it returns, if anything, replaces the
// result of the tool.
func (o *offloaded) after(_ agent.Context, called tool.Tool, _, result map[string]any, err error) (map[string]any, error) {
	if err != nil {
		if s := err.Error(); len(s) > o.limit {
			return nil, errors.New(cut(s, previewBytes))
		}
		return nil, nil
	}
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) <= o.limit || called.Name() == readResult {
		return nil, nil
	}
	text, isText := result["output"].(string)
	if !isText {
		text = string(encoded)
	}
	hint := ""
	if flat, fields, ok := flatten(text); ok {
		text = flat
		hint = " It is JSON, saved with one line per value, so a pattern can match fields, positions and values. Fields: " + strings.Join(fields, ", ")
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	if err := os.WriteFile(o.path(o.saved+1), []byte(text), 0o600); err != nil {
		return map[string]any{"note": "The result is too large to show, and saving it failed: " + err.Error(), "preview": cut(text, previewBytes)}, nil
	}
	o.saved++
	return map[string]any{
		"result_id": o.saved,
		"note":      fmt.Sprintf("The result is too large to show: %d bytes in %d lines. This is only its start. Search it, or read more, with %s.%s", len(encoded), strings.Count(text, "\n")+1, readResult, hint),
		"preview":   cut(text, previewBytes),
	}, nil
}

type readArgs struct {
	ResultID int    `json:"result_id"`
	Pattern  string `json:"pattern,omitempty" jsonschema:"regular expression, ignoring case; only matching lines are returned, such as tag_name = or \\[3\\]\\. for all of the fourth entry"`
	FromLine int    `json:"from_line,omitempty" jsonschema:"first line to look at, 1 if left out"`
}

func (o *offloaded) readTool() (tool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name: readResult, Description: "Searches a tool result that was too large to show, like grep, or reads it from a line on. Prefer a pattern.",
	}, func(_ agent.Context, args readArgs) (map[string]any, error) {
		text, err := o.read(args)
		if err != nil {
			return map[string]any{"error": err.Error()}, nil
		}
		return map[string]any{"output": text}, nil
	})
}

// read returns numbered lines, at most about half of the limit.
func (o *offloaded) read(args readArgs) (string, error) {
	text, err := os.ReadFile(o.path(args.ResultID))
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("there is no result %d", args.ResultID)
	}
	if err != nil {
		return "", err
	}
	pattern, err := regexp.Compile("(?i)" + args.Pattern)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	lines := strings.Split(string(text), "\n")
	for i := max(args.FromLine, 1) - 1; i < len(lines); i++ {
		match := pattern.FindStringIndex(lines[i])
		if match == nil {
			continue
		}
		if out.Len() > o.limit/2 {
			fmt.Fprintf(&out, "There is more, go on with from_line %d.", i+1)
			break
		}
		start := 0
		if match[1] > lineBytes { // show the match, not the start of the line
			start = max(match[0]-lineBytes/4, 0)
		}
		fmt.Fprintf(&out, "%d: %s\n", i+1, cut(lines[i][start:], lineBytes))
	}
	if out.Len() == 0 {
		return "No lines found.", nil
	}
	return out.String(), nil
}

// flatten writes JSON with one line per value, such as .items[3].name = "a", and returns
// its fields, such as .items[].name, those at the top first. It is not ok if text is not
// JSON, or gets too large.
//
// Not a query language like jq: a program in it can use up all memory, and the model
// reads text that anyone can have written.
func flatten(text string) (flat string, fields []string, ok bool) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber() // keeps long numbers as they are
	var root any
	if !json.Valid([]byte(text)) || decoder.Decode(&root) != nil {
		return "", nil, false
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out) // ends each value with a new line
	encoder.SetEscapeHTML(false)
	seen := map[string]bool{}
	var write func(path, field string, value any)
	write = func(path, field string, value any) {
		if out.Len() > maxFlat {
			return
		}
		switch v := value.(type) {
		case map[string]any:
			for _, name := range slices.Sorted(maps.Keys(v)) {
				write(path+"."+name, field+"."+name, v[name])
			}
		case []any:
			for i, entry := range v {
				write(path+"["+strconv.Itoa(i)+"]", field+"[]", entry)
			}
		default:
			seen[field] = true
			out.WriteString(path + " = ")
			_ = encoder.Encode(v) // cannot fail, it was decoded from JSON
		}
	}
	write("", "", root)
	if out.Len() > maxFlat {
		return "", nil, false
	}
	fields = slices.SortedFunc(maps.Keys(seen), func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.Count(a, "."), strings.Count(b, ".")), cmp.Compare(a, b))
	})
	if len(fields) > maxFields {
		fields = append(fields[:maxFields], "...")
	}
	return strings.TrimSuffix(out.String(), "\n"), fields, true
}

// cut shortens s to n bytes.
func cut(s string, n int) string {
	if len(s) > n {
		s = s[:n] + "..."
	}
	return strings.ToValidUTF8(s, "") // a cut can split a character
}
