package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/share"
	"github.com/spf13/cobra"
)

func (a *app) lsCmd() *cobra.Command {
	var o api.ListOptions
	var kind string
	c := &cobra.Command{
		Use:   "ls",
		Short: "List your shares",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(true)
			if err != nil {
				return err
			}
			o.Kind = share.Kind(kind)
			list, err := client.List(cmd.Context(), o)
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(list)
			}
			tw := tabwriter.NewWriter(a.out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "SLUG\tKIND\tVIEWS\tSTATUS\tCREATED\tTITLE")
			for _, m := range list {
				fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\n", m.Slug, m.Kind, m.ViewCount, status(m), m.CreatedAt.Local().Format("2006-01-02 15:04"), m.Title)
			}
			return tw.Flush()
		},
	}
	c.Flags().StringVar(&kind, "kind", "", "filter by kind")
	c.Flags().StringVar(&o.Status, "status", "", "active|expired")
	c.Flags().StringVarP(&o.Q, "query", "q", "", "search title/slug")
	c.Flags().IntVar(&o.Limit, "limit", 50, "max results")
	return c
}

func status(m api.Manifest) string {
	s := m.Status
	if m.Status == "active" {
		if m.ExpiresAt != nil {
			s += " until " + m.ExpiresAt.Local().Format("Jan 2 15:04")
		}
		if m.MaxViews != nil {
			s += fmt.Sprintf(" (%d/%d views)", m.ViewCount, *m.MaxViews)
		}
	}
	return s
}

func (a *app) printManifest(m api.Manifest) error {
	if a.jsonOut {
		return a.printJSON(m)
	}
	fmt.Fprintf(a.out, "URL:      %s\nTitle:    %s\nKind:     %s\nVersion:  %d\nStatus:   %s\nViews:    %d\nCreated:  %s\n",
		m.URL, m.Title, m.Kind, m.Version, status(m), m.ViewCount, m.CreatedAt.Local().Format(time.DateTime))
	if m.Collab {
		fmt.Fprintln(a.out, "Collab:   on (anyone with the link can edit and comment)")
	}
	for _, f := range m.Files {
		fmt.Fprintf(a.out, "File:     %s (%s, %d bytes)\n", f.Path, f.MIME, f.Size)
	}
	return nil
}

func (a *app) infoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "info SLUG|URL",
		Short: "Show one of your shares",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(true)
			if err != nil {
				return err
			}
			m, err := client.Get(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printManifest(m)
		},
	}
}

func (a *app) lifecycleCmd(name, short string) *cobra.Command {
	return &cobra.Command{
		Use:   name + " SLUG|URL",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(true)
			if err != nil {
				return err
			}
			op := client.Expire
			if name == "revive" {
				op = client.Revive
			}
			m, err := op(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(m)
			}
			fmt.Fprintf(a.out, "%s: %s\n", m.URL, status(m))
			return nil
		},
	}
}

func (a *app) rmCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rm SLUG|URL",
		Short: "Delete a share (content purged after 7 days)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(true)
			if err != nil {
				return err
			}
			if err := client.Delete(cmd.Context(), args[0]); err != nil {
				return err
			}
			if !a.jsonOut {
				fmt.Fprintf(a.out, "deleted %s\n", api.SlugOf(args[0]))
			}
			return nil
		},
	}
}

func (a *app) openCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "open SLUG|URL",
		Short: "Open a share in the browser",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			u := args[0]
			if !strings.Contains(u, "://") {
				u = resolveServer(a.server) + "/" + u
			}
			return openURL(u)
		},
	}
}

func (a *app) readCmd() *cobra.Command {
	var raw bool
	var path string
	c := &cobra.Command{
		Use:   "read URL|SLUG",
		Short: "Read any public share: manifest summary and content (no token needed)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, _ := a.client(false)
			m, err := client.Manifest(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.jsonOut && !raw {
				return a.printJSON(m)
			}
			if len(m.Files) == 0 {
				return errors.New("share has no files")
			}
			f := m.Files[0]
			if path != "" {
				found := false
				for _, c := range m.Files {
					if c.Path == path {
						f, found = c, true
					}
				}
				if !found {
					return fmt.Errorf("no file %q in share", path)
				}
			}
			textual := m.Kind == share.KindMarkdown || m.Kind == share.KindText || m.Kind == share.KindHTML
			if !raw && !textual {
				return a.printManifest(m)
			}
			if !raw {
				fmt.Fprintf(a.errOut, "# %s (%s) %s\n", m.Title, m.Kind, m.URL)
			}
			body, _, err := client.Raw(cmd.Context(), f.RawURL)
			if err != nil {
				return err
			}
			defer body.Close()
			_, err = io.Copy(a.out, body)
			return err
		},
	}
	c.Flags().BoolVar(&raw, "raw", false, "write the file's bytes to stdout")
	c.Flags().Bool("text", true, "print text content (default for markdown/text/html)")
	c.Flags().StringVar(&path, "path", "", "file inside the share")
	return c
}

func (a *app) tokenCmd() *cobra.Command {
	c := &cobra.Command{Use: "token", Short: "Manage the API token used by js"}
	c.AddCommand(&cobra.Command{
		Use:   "set [TOKEN]",
		Short: "Store a token (from `jsd token create`) in the Keychain",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tok := ""
			if len(args) == 1 {
				tok = args[0]
			} else {
				fmt.Fprint(a.errOut, "Paste token: ")
				line, _ := bufio.NewReader(a.stdin).ReadString('\n')
				tok = strings.TrimSpace(line)
			}
			if !strings.HasPrefix(tok, "js_") {
				return errors.New("that doesn't look like a Just Share token (js_…)")
			}
			srv := resolveServer(a.server)
			where, err := storeToken(srv, tok)
			if err != nil {
				return err
			}
			fmt.Fprintf(a.out, "token for %s saved to %s\n", srv, where)
			return nil
		},
	})
	return c
}
