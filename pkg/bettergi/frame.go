// Package bettergi converts BetterGI's Genshin data (the community
// bettergi-scripts-list checkout: coordinate routes and combat strategies)
// into an AliceLoop attachment pack: node.Route and node.MapFrame
// attachments, the BetterGI source files kept verbatim, per-character combat
// macro data, and an import report that says which routes can run and why
// the others cannot.
//
// The importer reads only local files the owner supplies. It never copies
// map images, feature files, templates or models into a pack: those are game
// artwork and BetterGI build outputs, so the pack names them as external
// files instead.
package bettergi

import "github.com/portwatcher/aliceloop/pkg/node"

// BetterGI's Teyvat map constants, read from TeyvatMap.cs and
// SceneBaseMap.cs (BetterGI main, version FrameSourceVersion). The map image
// is GameMapCols × GameMapRows blocks of TeyvatBlockWidth pixels; the game
// origin sits at the bottom-right corner of block (GameMapLeftCols,
// GameMapUpRows) counted from the top-left.
const (
	TeyvatBlockWidth = 2048
	TeyvatMapCols    = 22
	TeyvatMapRows    = 19
	TeyvatLeftCols   = 15
	TeyvatUpRows     = 11

	TeyvatOriginX = (TeyvatLeftCols + 1) * TeyvatBlockWidth // 32768
	TeyvatOriginY = (TeyvatUpRows + 1) * TeyvatBlockWidth   // 24576
	// TeyvatScale is image pixels per game unit. BetterGI game coordinates
	// are "1024-level": SceneBaseMap divides by blockWidth / 1024.
	TeyvatScale = TeyvatBlockWidth / 1024

	// FrameSourceVersion and FrameSourceCommit identify the BetterGI source
	// the constants were read from. Routes whose bgi_version is newer are
	// flagged: a later map expansion may have moved the origin.
	FrameSourceVersion = "0.66.3-alpha.1"
	FrameSourceCommit  = "39bb31b5c61a10a3474f1a53b2f1bf4807853b4f"

	// TeyvatMapName is BetterGI's MapTypes.Teyvat; a route without
	// info.map_name defaults to it (PathingTaskInfo.MapName).
	TeyvatMapName = "Teyvat"

	// TeyvatFrameID is the map_frame attachment and TeyvatMapID the
	// world_map attachment it is drawn on (external: never in the pack).
	TeyvatFrameID = "bettergi_teyvat"
	TeyvatMapID   = "bettergi_teyvat_map"
	// FrameUnits names the frame's coordinate space: BetterGI game units
	// with x growing east and y growing north.
	FrameUnits = "bettergi_game_east_north"
)

// GameToImage converts BetterGI game coordinates to Teyvat map image pixels
// (SceneBaseMap.ConvertGenshinMapCoordinatesToImageCoordinates).
func GameToImage(x, y float64) (float64, float64) {
	return TeyvatOriginX - x*TeyvatScale, TeyvatOriginY - y*TeyvatScale
}

// ImageToGame converts Teyvat map image pixels to BetterGI game coordinates
// (SceneBaseMap.ConvertImageCoordinatesToGenshinMapCoordinates):
// game = (origin − image_px) / 2 on both axes.
func ImageToGame(px, py float64) (float64, float64) {
	return (TeyvatOriginX - px) / TeyvatScale, (TeyvatOriginY - py) / TeyvatScale
}

// GameToFrame converts BetterGI game coordinates to the frame's. node.MapFrame
// has a positive scale and can flip only y, while BetterGI flips both axes
// (its x grows west), so the frame's x is the negated game x. y is unchanged
// and the frame's y axis is "up".
func GameToFrame(x, y float64) (float64, float64) { return -x, y }

// FrameToGame is the inverse of GameToFrame.
func FrameToGame(fx, fy float64) (float64, float64) { return -fx, fy }

// TeyvatFrame is the map_frame attachment for routes on BetterGI's Teyvat
// map: image pixel = origin + frame coordinate × 2, y up.
func TeyvatFrame() node.MapFrame {
	return node.MapFrame{
		ID:      TeyvatFrameID,
		Image:   TeyvatMapID,
		Units:   FrameUnits,
		OriginX: TeyvatOriginX,
		OriginY: TeyvatOriginY,
		Scale:   TeyvatScale,
		YAxis:   "up",
	}
}

// MapDescription is map.json: the BetterGI Teyvat frame in BetterGI's own
// terms, the constants it was derived from, and where the owner's map image
// is (never copied into the pack).
type MapDescription struct {
	MapName       string        `json:"map_name"`
	Image         ExternalFile  `json:"image"`
	Features      []string      `json:"features,omitempty"`
	BlockWidth    int           `json:"block_width"`
	Origin        [2]int        `json:"origin"`
	ImageScale    int           `json:"image_scale"`
	GameFromImage string        `json:"game_from_image"`
	Frame         string        `json:"frame"`
	FrameFromGame string        `json:"frame_from_game"`
	Covers        FrameCoverage `json:"covers"`
	BetterGI      FrameSource   `json:"bettergi"`
}

// FrameCoverage says which routes the frame applies to.
type FrameCoverage struct {
	MapNames      []string `json:"map_names"`
	MaxBGIVersion string   `json:"max_bgi_version"`
}

// FrameSource records the BetterGI constants the frame was derived from.
type FrameSource struct {
	Version     string         `json:"version"`
	Commit      string         `json:"commit"`
	SourceFiles []string       `json:"source_files"`
	Constants   []NamedInteger `json:"constants"`
}

// NamedInteger is one source constant.
type NamedInteger struct {
	Name  string `json:"name"`
	Value int    `json:"value"`
}

func teyvatDescription(image ExternalFile, features []string) MapDescription {
	return MapDescription{
		MapName:       TeyvatMapName,
		Image:         image,
		Features:      features,
		BlockWidth:    TeyvatBlockWidth,
		Origin:        [2]int{TeyvatOriginX, TeyvatOriginY},
		ImageScale:    TeyvatScale,
		GameFromImage: "game = (origin - image_px) / (block_width / 1024) on both axes",
		Frame:         "map/" + TeyvatFrameID + ".json",
		FrameFromGame: "frame_x = -game_x, frame_y = game_y; image_px = origin + frame * image_scale with y up",
		Covers:        FrameCoverage{MapNames: []string{TeyvatMapName}, MaxBGIVersion: FrameSourceVersion},
		BetterGI: FrameSource{
			Version: FrameSourceVersion,
			Commit:  FrameSourceCommit,
			SourceFiles: []string{
				"BetterGenshinImpact/GameTask/Common/Map/Maps/TeyvatMap.cs",
				"BetterGenshinImpact/GameTask/Common/Map/Maps/Base/SceneBaseMap.cs",
			},
			Constants: []NamedInteger{
				{"GameMapRows", TeyvatMapRows}, {"GameMapCols", TeyvatMapCols},
				{"GameMapUpRows", TeyvatUpRows}, {"GameMapLeftCols", TeyvatLeftCols},
				{"TeyvatMapImageBlockWidth", TeyvatBlockWidth},
			},
		},
	}
}
