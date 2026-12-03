package messagecmd

import (
	"context"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
	"github.com/Tencent/WeKnora/cli/internal/output"
	"github.com/Tencent/WeKnora/cli/internal/text"
	sdk "github.com/Tencent/WeKnora/client"
)

const maxMessagesPerPage = 200

// messageListFields enumerates the projectable scalar fields of sdk.Message
// (nested knowledge_references / agent_steps are intentionally excluded).
var messageListFields = []string{
	"id", "session_id", "request_id", "role", "content",
	"is_completed", "channel", "created_at", "updated_at",
}

type ListOptions struct {
	SessionID string
	Limit     int
	// Before filters strictly before an RFC3339 timestamp.
	Before string
	// Cursor continues from a server-issued opaque bookmark.
	Cursor string
}

// ListService is the narrow SDK surface this command depends on.
type ListService interface {
	LoadMessagesPage(ctx context.Context, sessionID string, page sdk.MessagePageOptions,
		opts ...sdk.ResourceURLOptions,
	) (*sdk.MessageListResponse, error)
}

// NewCmdList builds `weknora message list --session <id>`.
func NewCmdList(f *cmdutil.Factory) *cobra.Command {
	opts := &ListOptions{}
	cmd := &cobra.Command{
		Use:   "list --session <session-id>",
		Short: "List a page of session messages (oldest first)",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			fopts, err := cmdutil.CheckFormatFlag(c)
			if err != nil {
				return err
			}
			fopts.ResolveDefault(iostreams.IO.IsStdoutTTY())
			// Validate static input before building the client so a bad --limit
			// returns input.invalid_argument (exit 5), not an auth error (exit 3).
			if err := validateListOpts(opts); err != nil {
				return err
			}
			cli, err := f.Client()
			if err != nil {
				return err
			}
			return runList(c.Context(), opts, fopts, cli)
		},
	}
	cmd.Flags().StringVar(&opts.SessionID, "session", "", "Session id to load messages from")
	_ = cmd.MarkFlagRequired("session")
	cmd.Flags().IntVarP(&opts.Limit, "limit", "L", 30, "Maximum messages to return — server-side page size (1..200)")
	cmd.Flags().StringVar(&opts.Before, "before", "",
		"Only messages strictly before this RFC3339 timestamp (time filter)")
	cmd.Flags().StringVar(&opts.Cursor, "cursor", "", "Continue from the previous page's next_cursor bookmark")
	cmd.MarkFlagsMutuallyExclusive("before", "cursor")
	cmdutil.AddFormatFlag(cmd, messageListFields...)
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor: "List a page of messages in a session. " +
			"Use --cursor with the returned meta.next_cursor to page further back; --before is a strict time filter.",
		RequiredFlags: []string{"--session <session-id>"},
		Examples: []string{
			"weknora message list --session sess_abc",
			"weknora message list --session sess_abc --cursor '<next_cursor>'",
			"weknora message list --session sess_abc --limit 100 --before 2026-06-01T00:00:00Z",
		},
		Output: "envelope.data is an array of Message objects; meta.count is the number returned. " +
			"Pass nonempty meta.next_cursor as --cursor for the next page; " +
			"an empty cursor means the start of history. " +
			"Missing cursor metadata identifies an older server, not EOF.",
	})
	return cmd
}

// validateListOpts checks the page size and mutually exclusive positions. Called from RunE before the client is built
// (so a bad value surfaces as exit 5, not an auth error) and at runList's top
// for direct callers; idempotent.
func validateListOpts(opts *ListOptions) error {
	if opts.Cursor != "" && opts.Before != "" {
		return &cmdutil.Error{
			Code:    cmdutil.CodeInputInvalidArgument,
			Message: "--cursor and --before cannot be used together",
		}
	}
	if opts.Limit < 1 || opts.Limit > maxMessagesPerPage {
		return &cmdutil.Error{
			Code:    cmdutil.CodeInputInvalidArgument,
			Message: fmt.Sprintf("--limit must be in 1..200, got %d", opts.Limit),
		}
	}
	return nil
}

func runList(ctx context.Context, opts *ListOptions, fopts *cmdutil.FormatOptions, svc ListService) error {
	if err := validateListOpts(opts); err != nil {
		return err
	}
	before, err := cmdutil.ParseTimeFlag("--before", opts.Before)
	if err != nil {
		return err
	}
	page, err := svc.LoadMessagesPage(ctx, opts.SessionID, sdk.MessagePageOptions{
		Limit: opts.Limit, Cursor: opts.Cursor, BeforeTime: before,
	})
	if err != nil {
		return cmdutil.WrapHTTP(err, "list messages for session %s", opts.SessionID)
	}
	items := page.Data
	if items == nil {
		items = []sdk.Message{} // JSON [] not null
	}
	if fopts.WantsJSON() {
		// has_more retains its existing client-truncation meaning; the server
		// bookmark is passed through separately, including an explicit EOF.
		meta := &output.Meta{Count: output.IntPtr(len(items)), NextCursor: page.NextCursor}
		return fopts.Emit(iostreams.IO.Out, items, meta)
	}
	w := iostreams.IO.Out
	if len(items) == 0 {
		if _, err := fmt.Fprintln(w, "(no messages)"); err != nil {
			return err
		}
	} else {
		now := time.Now()
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		if _, err := fmt.Fprintln(tw, "ID\tROLE\tCONTENT\tCREATED"); err != nil {
			return err
		}
		for _, m := range items {
			if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
				m.ID, m.Role, text.OneLine(60, m.Content), text.FuzzyAgo(now, m.CreatedAt)); err != nil {
				return err
			}
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if page.NextCursor != nil && *page.NextCursor != "" {
		_, err := fmt.Fprintf(w, "\nNext cursor: %s\n", *page.NextCursor)
		return err
	}
	return nil
}
