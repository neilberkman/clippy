package clippy

import (
	"errors"
	"strings"
	"testing"
)

func TestSlackCopyValidatesBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name     string
		markdown string
		expected int
		preview  bool
		wantErr  bool
	}{
		{"preview", "```\ncode\n```", 1, true, false},
		{"table instead of fence", "| a | b |\n|---|---|\n| 1 | 2 |", 1, false, true},
		{"inline instead of block", "``\na  b\nc  d\n``", 1, false, true},
		{"literal newline escapes", "```\\ncode\\n```", 1, false, true},
		{"missing second block", "```\ncode\n```", 2, false, true},
		{"zero is a real expectation", "```\ncode\n```", 0, false, true},
		{"negative expectation", "text", -1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := copySlackWithOptions(tc.markdown, SlackCopyOptions{
				Preview: tc.preview, ExpectedCodeBlocks: &tc.expected,
			}, func(_, _, _ string) error {
				t.Fatal("clipboard writer called during preview or failed validation")
				return nil
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want error = %v", err, tc.wantErr)
			}
			if report != nil && report.Copied {
				t.Fatal("reported a copy without writing")
			}
			if tc.expected >= 0 && report == nil {
				t.Fatal("missing formatting report")
			}
		})
	}
}

func TestSlackCopyReportsWriteOutcome(t *testing.T) {
	for _, writeErr := range []error{nil, errors.New("clipboard unavailable")} {
		var calls int
		expected := 1
		report, err := copySlackWithOptions("```\n  a  b\n  c  d\n```", SlackCopyOptions{ExpectedCodeBlocks: &expected}, func(delta, blockKit, plainText string) error {
			calls++
			if blockKit != "" {
				t.Errorf("block kit written for a message without a table: %s", blockKit)
			}
			if !strings.Contains(delta, `"code-block":true`) || strings.Contains(plainText, "```") {
				t.Errorf("incorrect clipboard representations: %s / %q", delta, plainText)
			}
			return writeErr
		})
		if !errors.Is(err, writeErr) {
			t.Errorf("error = %v, want %v", err, writeErr)
		}
		if calls != 1 || report == nil {
			t.Fatalf("writes = %d, report = %+v", calls, report)
		}
		if report.Copied != (writeErr == nil) || report.Formatting.CodeLines != 2 {
			t.Errorf("incorrect report: %+v", report)
		}
	}
}

func TestSlackCopyChecksNativeTables(t *testing.T) {
	twoTables := "| a | b |\n|---|---|\n| 1 | 2 |\n\n| c | d |\n|---|---|\n| 3 | 4 |"
	inList := "- item\n\n  | a | b |\n  |---|---|\n  | 1 | 2 |"
	for _, tc := range []struct {
		name       string
		markdown   string
		tables     int
		codeBlocks *int
		wantErr    string
	}{
		{"two native tables", twoTables, 2, nil, ""},
		{"table in a list is not native", inList, 1, nil, "expected 1 native tables, rendered 0; clipboard unchanged. Each table_flattened warning names a table that became text rows, why, and what to change."},
		{"more tables than expected", twoTables, 1, nil, "expected 1 native tables, rendered 2; clipboard unchanged. Every pipe table outside lists and quotes and within Slack's limits becomes a native table."},
		{"no pipe table", "| a | b | without a delimiter row", 1, nil, "expected 1 native tables, rendered 0; clipboard unchanged. Found 0 pipe tables. A pipe table needs a header row, a delimiter row such as |---|---|, and each row on its own line, with real newlines."},
		{"both counts wrong", twoTables, 1, new(int(1)), "expected 1 code blocks, rendered 0; expected 1 native tables, rendered 2; clipboard unchanged."},
		{"negative", twoTables, -1, nil, "expected_native_tables must be a non-negative integer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes int
			report, err := copySlackWithOptions(tc.markdown, SlackCopyOptions{
				ExpectedNativeTables: &tc.tables, ExpectedCodeBlocks: tc.codeBlocks,
			}, func(_, blockKit, _ string) error {
				writes++
				if strings.Count(blockKit, `"type":"table"`) != tc.tables {
					t.Errorf("block kit = %s", blockKit)
				}
				return nil
			})
			if tc.wantErr == "" {
				if err != nil || writes != 1 || !report.Copied || report.Formatting.NativeTables != tc.tables {
					t.Fatalf("err = %v, writes = %d, report = %+v", err, writes, report)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want prefix %q", err, tc.wantErr)
			}
			if writes != 0 || (report != nil && report.Copied) {
				t.Fatalf("clipboard written despite failed check: writes = %d, report = %+v", writes, report)
			}
		})
	}
}
