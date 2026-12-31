package app

import (
	"fmt"
	"path/filepath"
	"time"

	"log/slog"

	"github.com/hawawa4/eirin/internal/store"
)

// LibraryFrame is the data exported to the frontend for the library view.
type LibraryFrame struct {
	NasPath    string  `json:"nasPath"`
	FileName   string  `json:"fileName"`
	FrameType  string  `json:"frameType"`
	Object     string  `json:"object"`
	Filter     string  `json:"filter"`
	ExpTime    float64 `json:"expTime"`
	Livetime   float64 `json:"livetime"`   // a stack's total exposure, seconds; 0 when unknown
	StackCount int     `json:"stackCount"` // subs in it; 0 when unknown
	DateObs    string  `json:"dateObs"`
	Gain       float64 `json:"gain"`
	CCDTemp    float64 `json:"ccdTemp"`
	Telescope  string  `json:"telescope"`
	Instrument string  `json:"instrument"`
	FileSize   int64   `json:"fileSize"`
	IsRejected bool    `json:"isRejected"`
	IsPublic   bool    `json:"isPublic"` // marked for the public gallery

	// ImgPath and HQPath are the files of the picture this final file belongs
	// to: its PNG/JPEG/TIFF export and its processed FITS ("" when it has no
	// such file). Only set for final images (see App.GetPictures).
	ImgPath string `json:"imgPath"`
	HQPath  string `json:"hqPath"`

	// Plate solve results (zero when not solved)
	RA         float64 `json:"ra"`
	Dec        float64 `json:"dec"`
	PixelScale float64 `json:"pixelScale"` // arcsec/pixel
	Rotation   float64 `json:"rotation"`   // degrees
	WCSSolved  bool    `json:"wcsSolved"`

	// Quality metrics from Siril analysis (zero-value when not yet analyzed)
	FWHM            float64 `json:"fwhm"`
	FWHMUnit        string  `json:"fwhmUnit"` // "px" or "arcsec"
	Background      float64 `json:"background"`
	Noise           float64 `json:"noise"`
	SNR             float64 `json:"snr"` // Background/Noise ratio
	StarCount       int64   `json:"starCount"`
	QualityAnalyzed bool    `json:"qualityAnalyzed"`
	// AnalysisError is set when Siril definitively failed on this frame; it is
	// then skipped by "Analyze" until the user forces a re-analysis.
	AnalysisError string `json:"analysisError"`

	// Moon phase at capture time (0=new moon, 1=full moon; -1 when dateObs unavailable)
	MoonPhase float64 `json:"moonPhase"`
}

// GetLibraryFrames returns all indexed frames under rootPath, converted to the
// LibraryFrame shape for the frontend library view.
func (a *App) GetLibraryFrames(rootPath string) ([]LibraryFrame, error) {
	frames, err := a.store().GetAllFramesUnder(rootPath)
	if err != nil {
		slog.Error("library: get frames", "err", err)
		return nil, fmt.Errorf("reading library: %w", err)
	}
	out := toLibraryFrames(frames)
	a.annotateLinks(rootPath, out)
	return out, nil
}

// GetLibraryFramesByType returns the indexed frames of one frame type (light,
// dark, flat, bias, …) under rootPath — e.g. calibration frames for the
// project frame picker, without loading the whole library.
func (a *App) GetLibraryFramesByType(rootPath string, frameType string) ([]LibraryFrame, error) {
	frames, err := a.store().GetFramesUnderByType(rootPath, frameType)
	if err != nil {
		slog.Error("library: get frames by type", "type", frameType, "err", err)
		return nil, fmt.Errorf("reading library: %w", err)
	}
	out := toLibraryFrames(frames)
	if frameType == store.FrameTypeProcessed || frameType == store.FrameTypeImage {
		a.annotateLinks(rootPath, out)
	}
	return out, nil
}

func toLibraryFrames(frames []store.Frame) []LibraryFrame {
	result := make([]LibraryFrame, 0, len(frames))
	for _, f := range frames {
		result = append(result, toLibraryFrame(f))
	}
	return result
}

// PagedLightFrames is returned by GetLightFramesPaged.
type PagedLightFrames struct {
	Frames  []LibraryFrame `json:"frames"`
	HasMore bool           `json:"hasMore"`
}

// GetLightObjects returns the sorted list of distinct object names for light frames under rootPath.
func (a *App) GetLightObjects(rootPath string) ([]string, error) {
	objects, err := a.store().GetDistinctObjects(rootPath, store.FrameTypeLight)
	if err != nil {
		slog.Error("library: get objects", "err", err)
		return nil, fmt.Errorf("reading library: %w", err)
	}
	return objects, nil
}

// GetLightFramesPaged returns a page of light frames under rootPath filtered to
// the given objects. offset=0 for the first page.
func (a *App) GetLightFramesPaged(rootPath string, objects []string, offset int) (PagedLightFrames, error) {
	frames, hasMore, err := a.store().GetLightFramesPaged(rootPath, objects, offset)
	if err != nil {
		slog.Error("library: paged lights", "err", err)
		return PagedLightFrames{Frames: []LibraryFrame{}}, fmt.Errorf("reading library: %w", err)
	}
	return PagedLightFrames{Frames: toLibraryFrames(frames), HasMore: hasMore}, nil
}

func toLibraryFrame(f store.Frame) LibraryFrame {
	moonPhase := -1.0
	for _, layout := range []string{
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, f.DateObs); err == nil {
			moonPhase = MoonIllumination(t)
			break
		}
	}

	return LibraryFrame{
		NasPath:         f.NasPath,
		FileName:        filepath.Base(f.NasPath),
		FrameType:       f.FrameType,
		Object:          f.Object,
		Filter:          f.Filter,
		ExpTime:         f.ExpTime,
		Livetime:        f.Livetime,
		StackCount:      f.StackCount,
		DateObs:         f.DateObs,
		Gain:            f.Gain,
		CCDTemp:         f.CCDTemp,
		Telescope:       f.Telescope,
		Instrument:      f.Instrument,
		FileSize:        f.FileSize,
		IsRejected:      f.Rejected,
		IsPublic:        f.Public,
		RA:              derefFloat(f.RA),
		Dec:             derefFloat(f.Dec),
		PixelScale:      derefFloat(f.PixelScale),
		Rotation:        derefFloat(f.Rotation),
		WCSSolved:       f.WCSSolved,
		FWHM:            derefFloat(f.FWHM),
		FWHMUnit:        f.FWHMUnit,
		Background:      derefFloat(f.Background),
		Noise:           derefFloat(f.Noise),
		SNR:             derefFloat(f.SNR),
		StarCount:       derefInt64(f.StarCount),
		QualityAnalyzed: f.QualityAnalyzed,
		AnalysisError:   f.AnalysisError,
		MoonPhase:       moonPhase,
	}
}

func derefFloat(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// SetFrameType lets the user manually override the classified type for a frame
// (e.g. to promote a stacked image to "processed").
func (a *App) SetFrameType(nasPath string, frameType string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	validTypes := map[string]bool{
		store.FrameTypeLight:     true,
		store.FrameTypeDark:      true,
		store.FrameTypeFlat:      true,
		store.FrameTypeBias:      true,
		store.FrameTypeStacked:   true,
		store.FrameTypeProcessed: true,
		store.FrameTypeImage:     true,
	}
	if !validTypes[frameType] {
		return nil
	}
	return a.store().SetFrameType(nasPath, frameType)
}
