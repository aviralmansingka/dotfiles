package unfurl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"path"
	"strconv"
	"strings"

	_ "golang.org/x/image/webp"

	"mission.local/prototype/internal/ports/bus"
)

var imageLinkExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

func imageLink(p *url.URL) bool { return imageLinkExts[strings.ToLower(path.Ext(p.Path))] }

func (r *Resolver) image(ctx context.Context, raw string, p *url.URL) (bus.Unfurl, error) {
	if r.Blobs == nil {
		return bus.Unfurl{}, errors.New("no blob store for image previews")
	}
	data, ctype, err := r.getN(ctx, "GET", raw, nil, map[string]string{"Accept": "image/*"}, r.MaxImage+1)
	if err != nil {
		return bus.Unfurl{}, err
	}
	if int64(len(data)) > r.MaxImage {
		return bus.Unfurl{}, fmt.Errorf("%s: image over %d bytes", raw, r.MaxImage)
	}
	if strings.HasPrefix(ctype, "text/") {
		return bus.Unfurl{}, errNoPreview
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return bus.Unfurl{}, fmt.Errorf("%s: %w", raw, err)
	}
	sha, err := r.Blobs.SaveBlob(ctx, data)
	if err != nil {
		return bus.Unfurl{}, err
	}
	return bus.Unfurl{URL: raw, Kind: bus.UnfurlImage, Site: strings.TrimPrefix(p.Host, "www."), Title: path.Base(p.Path),
		Fields: []bus.UnfurlField{{Key: "sha256", Value: sha}, {Key: "size", Value: strconv.Itoa(len(data))},
			{Key: "type", Value: "image/" + format}, {Key: "pixels", Value: fmt.Sprintf("%dx%d", cfg.Width, cfg.Height)}}}, nil
}
