package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/share"
	"github.com/spf13/cobra"
)

type putOpts struct {
	kind, title, ttl, slug, update, progress string
	views                                    int
	once, md, clip, noCopy                   bool
}

func addPutFlags(c *cobra.Command, o *putOpts) {
	f := c.Flags()
	f.StringVar(&o.kind, "kind", "", "html|markdown|image|video|document|file|text (default: detect)")
	f.BoolVar(&o.md, "md", false, "treat input as Markdown")
	f.StringVar(&o.title, "title", "", "title (default: file name)")
	f.StringVar(&o.ttl, "ttl", "", "expire after a duration, e.g. 90m, 24h, 7d (default: never)")
	f.IntVar(&o.views, "views", 0, "expire after N views")
	f.BoolVar(&o.once, "once", false, "burn after reading (same as --views 1)")
	f.StringVar(&o.slug, "slug", "", "custom slug, e.g. q3-report")
	f.StringVar(&o.update, "update", "", "publish as a new version of SLUG (same URL)")
	f.BoolVar(&o.clip, "clip", false, "share the clipboard (image or text)")
	f.BoolVar(&o.noCopy, "no-copy", false, "don't copy the URL to the clipboard")
	f.StringVar(&o.progress, "progress", "", "progress output: ndjson")
}

func (a *app) putCmd() *cobra.Command {
	o := &putOpts{}
	c := &cobra.Command{
		Use:   "put [path|-]",
		Short: "Share a file, stdin (-) or the clipboard (--clip)",
		Args:  cobra.MaximumNArgs(1),
		RunE:  func(cmd *cobra.Command, args []string) error { return a.put(cmd, args, o) },
	}
	addPutFlags(c, o)
	return c
}

func (a *app) put(cmd *cobra.Command, args []string, o *putOpts) error {
	if len(args) > 1 {
		return errors.New("one file at a time (folder shares arrive in v1)")
	}
	ndjson := o.progress == "ndjson"
	if o.progress != "" && !ndjson {
		return fmt.Errorf("unknown --progress %q (supported: ndjson)", o.progress)
	}
	emitErr := func(err error) error {
		if ndjson {
			a.printJSON(api.ProgressEvent{Phase: "error", Error: err.Error()})
		}
		return err
	}
	client, err := a.client(true)
	if err != nil {
		return emitErr(err)
	}
	opts := api.PutOptions{Kind: share.Kind(o.kind), Title: o.title, TTL: o.ttl, Slug: o.slug, Update: o.update}
	if o.md {
		opts.Kind = share.KindMarkdown
	}
	if o.once {
		o.views = 1
	}
	if o.views > 0 {
		opts.MaxViews = &o.views
	}
	switch {
	case o.clip:
		tmp, err := os.MkdirTemp("", "js-clip-")
		if err != nil {
			return emitErr(err)
		}
		defer os.RemoveAll(tmp)
		item, err := readClipboard(tmp)
		if err != nil {
			return emitErr(fmt.Errorf("clipboard: %w", err))
		}
		f, err := api.OpenLocal(item.Path, item.Name)
		if err != nil {
			return emitErr(err)
		}
		f.MIME = item.MIME
		opts.Files = []api.LocalFile{f}
	case len(args) == 1 && args[0] == "-":
		b, err := io.ReadAll(a.stdin)
		if err != nil {
			return emitErr(err)
		}
		name, mime := "stdin.txt", "text/plain"
		if opts.Kind == share.KindMarkdown {
			name, mime = "stdin.md", "text/markdown"
		}
		opts.Files = []api.LocalFile{{Path: name, MIME: mime, Size: int64(len(b)), Open: func() (io.ReadSeekCloser, error) {
			return readSeekNopCloser{bytes.NewReader(b)}, nil
		}}}
	case len(args) == 1:
		f, err := api.OpenLocal(args[0], "")
		if err != nil {
			return emitErr(err)
		}
		opts.Files = []api.LocalFile{f}
	default:
		return errors.New("nothing to share: pass a path, - for stdin, or --clip")
	}
	if ndjson {
		opts.Progress = func(ev api.ProgressEvent) { a.printJSON(ev) }
	}
	fr, err := client.Put(cmd.Context(), opts)
	if err != nil {
		return emitErr(err)
	}
	copied := !o.noCopy && copyToClipboard(fr.URL)
	switch {
	case ndjson:
	case a.jsonOut:
		return a.printJSON(fr)
	default:
		note := ""
		if copied {
			note = "  (copied)"
		}
		fmt.Fprintf(a.out, "✓ %s%s\n", fr.URL, note)
	}
	return nil
}

type readSeekNopCloser struct{ *bytes.Reader }

func (readSeekNopCloser) Close() error { return nil }
