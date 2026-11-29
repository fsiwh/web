package model

const MediaPageSize = 24

type Image struct {
	ID, Title, Description string
	AlbumCover             bool
}

type Album struct {
	ID, Title     string
	OriginalCount int
	Cover         Image
}
