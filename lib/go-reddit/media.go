package reddit

// Media is a media content item.
type Media struct {
	Oembed Oembed `json:"oembed"`
	Type   string `json:"type"`
}

// Oembed contains embedding information for a media item.
type Oembed struct {
	Description     string `json:"description"`
	HTML            string `json:"html"`
	Height          int    `json:"height"`
	ProviderName    string `json:"provider_name"`
	ProviderURL     string `json:"provider_url"`
	ThumbnailHeight int    `json:"thumbnail_height"`
	ThumbnailURL    string `json:"thumbnail_url"`
	ThumbnailWidth  int    `json:"thumbnail_width"`
	Title           string `json:"title"`
	Type            string `json:"type"`
	Version         string `json:"version"`
	Width           int    `json:"width"`
}

// Preview holds the images reddit generates for a link.
type Preview struct {
	Images []PreviewImage `json:"images"`
}

type PreviewImage struct {
	Source PreviewSource `json:"source"`
}

type PreviewSource struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// MediaMetadata describes one media item of a gallery, keyed by its media id.
type MediaMetadata struct {
	Status string             `json:"status"`
	Kind   string             `json:"e"`
	Source MediaMetadataImage `json:"s"`
}

type MediaMetadataImage struct {
	URL string `json:"u"`
	GIF string `json:"gif"`
}

// GalleryData lists a gallery's items in display order.
type GalleryData struct {
	Items []GalleryItem `json:"items"`
}

type GalleryItem struct {
	MediaID string `json:"media_id"`
	Caption string `json:"caption"`
}
