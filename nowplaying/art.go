package nowplaying

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"slices"
	"sync"
)

const DefaultArtLimit = 256

type Art struct {
	Limit  int
	images map[string]Image
	mu     sync.Mutex
	order  []string
}

type Image struct {
	Data   []byte
	Height int
	Type   string
	Width  int
}

func Decode(b []byte) (Image, bool) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || (format != "jpeg" && format != "png") {
		return Image{}, false
	}
	return Image{Data: b, Height: cfg.Height, Type: "image/" + format, Width: cfg.Width}, true
}

func Hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func (a *Art) Put(img Image) string {
	h := Hash(img.Data)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.images == nil {
		a.images = map[string]Image{}
	}
	if _, ok := a.images[h]; ok {
		a.touch(h)
		return h
	}
	a.images[h] = img
	a.order = append(a.order, h)
	for len(a.order) > cmp.Or(a.Limit, DefaultArtLimit) {
		delete(a.images, a.order[0])
		a.order = a.order[1:]
	}
	return h
}

func (a *Art) Get(hash string) (Image, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	img, ok := a.images[hash]
	if ok {
		a.touch(hash)
	}
	return img, ok
}

func (a *Art) touch(h string) {
	if i := slices.Index(a.order, h); i >= 0 {
		a.order = append(slices.Delete(a.order, i, i+1), h)
	}
}
