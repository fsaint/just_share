package share

import (
	"path"
	"strings"
)

// Kind is how a share is rendered.
type Kind string

const (
	KindHTML     Kind = "html"
	KindMarkdown Kind = "markdown"
	KindImage    Kind = "image"
	KindVideo    Kind = "video"
	KindDocument Kind = "document"
	KindFile     Kind = "file"
	KindBundle   Kind = "bundle"
	KindText     Kind = "text"
)

var extKinds = map[string]Kind{
	".html": KindHTML, ".htm": KindHTML,
	".md": KindMarkdown, ".markdown": KindMarkdown,
	".png": KindImage, ".jpg": KindImage, ".jpeg": KindImage, ".gif": KindImage, ".webp": KindImage,
	".heic": KindImage, ".avif": KindImage, ".svg": KindImage,
	".mp4": KindVideo, ".m4v": KindVideo, ".mov": KindVideo, ".webm": KindVideo,
	".pdf": KindDocument, ".docx": KindDocument, ".doc": KindDocument, ".xlsx": KindDocument, ".xls": KindDocument,
	".pptx": KindDocument, ".ppt": KindDocument, ".key": KindDocument, ".pages": KindDocument, ".numbers": KindDocument,
	".odt": KindDocument, ".ods": KindDocument, ".odp": KindDocument, ".rtf": KindDocument,
	".txt": KindText, ".log": KindText,
}

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool {
	switch k {
	case KindHTML, KindMarkdown, KindImage, KindVideo, KindDocument, KindFile, KindBundle, KindText:
		return true
	}
	return false
}

// DetectKind picks a kind from the file extension, falling back to the MIME type.
func DetectKind(filename, mime string) Kind {
	if k, ok := extKinds[strings.ToLower(path.Ext(filename))]; ok {
		return k
	}
	m := strings.ToLower(mime)
	switch {
	case strings.HasPrefix(m, "text/html"):
		return KindHTML
	case strings.HasPrefix(m, "text/markdown"):
		return KindMarkdown
	case strings.HasPrefix(m, "image/"):
		return KindImage
	case strings.HasPrefix(m, "video/"):
		return KindVideo
	case m == "application/pdf":
		return KindDocument
	case strings.HasPrefix(m, "text/plain"):
		return KindText
	}
	return KindFile
}
