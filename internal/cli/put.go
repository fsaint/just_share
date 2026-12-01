package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/exifgps"
	"github.com/fsaint/justshare/internal/share"
	"github.com/spf13/cobra"
)

type putOpts struct {
	kind, title, ttl, slug, update, progress string
	views                                    int
	once, md, clip, noCopy, keepGPS          bool
	collab, force                            bool
}

// gpsMIMEs and gpsExts are photo formats whose EXIF/XMP may carry a location.
// Extensions are checked too: Go's MIME table doesn't know .heic/.heif.
var (
	gpsMIMEs = map[string]bool{"image/jpeg": true, "image/heic": true, "image/heif": true,
		"image/png": true, "image/tiff": true, "image/webp": true}
	gpsExts = map[string]bool{".jpg": true, ".jpeg": true, ".heic": true, ".heif": true,
		".png": true, ".tif": true, ".tiff": true, ".webp": true, ".dng": true}
)

const maxStripSize = 512 << 20

// stripGPS swaps f's content for a GPS-free in-memory copy when it is a photo with a location.
// The file on disk is never modified. Unreadable or oversized files are left as they are.
func stripGPS(f api.LocalFile) (api.LocalFile, error) {
	ext := strings.ToLower(path.Ext(f.Path))
	if (!gpsMIMEs[f.MIME] && !gpsExts[ext]) || f.Size > maxStripSize {
		return f, nil
	}
	r, err := f.Open()
	if err != nil {
		return f, err
	}
	b, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		return f, err
	}
	out, changed := exifgps.Strip(b)
	if !changed {
		return f, nil
	}
	f.Size = int64(len(out))
	f.Open = func() (io.ReadSeekCloser, error) { return readSeekNopCloser{bytes.NewReader(out)}, nil }
	return f, nil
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
	f.BoolVar(&o.collab, "collab", false, "let anyone with the link edit and comment (Markdown only)")
	f.BoolVar(&o.force, "force", false, "with --update: publish over edits made from the link")
	f.BoolVar(&o.clip, "clip", false, "share the clipboard (image or text)")
	f.BoolVar(&o.noCopy, "no-copy", false, "don't copy the URL to the clipboard")
	f.StringVar(&o.progress, "progress", "", "progress output: ndjson")
	f.BoolVar(&o.keepGPS, "keep-gps", false, "keep GPS location in photos (stripped by default)")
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
	switch {
	case o.collab && o.update != "":
		return errors.New("--collab applies when a share is created; for an existing one use `js collab SLUG on`")
	case o.force && o.update == "":
		return errors.New("--force only applies with --update")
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
	opts := api.PutOptions{Kind: share.Kind(o.kind), Title: o.title, TTL: o.ttl, Slug: o.slug, Update: o.update, Collab: o.collab, Force: o.force}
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
	if !o.keepGPS {
		for i := range opts.Files {
			if opts.Files[i], err = stripGPS(opts.Files[i]); err != nil {
				return emitErr(err)
			}
		}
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
