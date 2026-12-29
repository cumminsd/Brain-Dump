package mdmeta

import (
	"path"
	"strings"
)

const (
	AssetCategoryImages     = "images"
	AssetCategoryPDFs       = "pdfs"
	AssetCategoryWord       = "word"
	AssetCategoryExcel      = "excel"
	AssetCategoryPowerPoint = "powerpoint"
	AssetCategoryAudio      = "audio"
	AssetCategoryHTML       = "html"
	AssetCategoryOther      = "other"
)

var extCategories = map[string]string{
	".png":  AssetCategoryImages,
	".jpg":  AssetCategoryImages,
	".jpeg": AssetCategoryImages,
	".gif":  AssetCategoryImages,
	".webp": AssetCategoryImages,
	".svg":  AssetCategoryImages,
	".pdf":  AssetCategoryPDFs,
	".docx": AssetCategoryWord,
	".doc":  AssetCategoryWord,
	".xlsx": AssetCategoryExcel,
	".xls":  AssetCategoryExcel,
	".csv":  AssetCategoryExcel,
	".pptx": AssetCategoryPowerPoint,
	".ppt":  AssetCategoryPowerPoint,
	".opus": AssetCategoryAudio,
	".wav":  AssetCategoryAudio,
	".mp3":  AssetCategoryAudio,
	".m4a":  AssetCategoryAudio,
	".flac": AssetCategoryAudio,
	".html": AssetCategoryHTML,
	".htm":  AssetCategoryHTML,
}

// AssetCategoryForFilename deterministically maps a filename's extension to its category.
func AssetCategoryForFilename(name string) string {
	if cat, ok := extCategories[strings.ToLower(path.Ext(name))]; ok {
		return cat
	}
	return AssetCategoryOther
}

// IsKnownAssetExtension reports whether ext (case-insensitive, with leading dot)
// maps to a known non-Markdown asset category.
func IsKnownAssetExtension(ext string) bool {
	_, ok := extCategories[strings.ToLower(ext)]
	return ok
}

// ClassifyAssetCategory determines the asset category for a Mind-relative path,
// preferring an explicit assets/<category>/ prefix and falling back to extension lookup.
func ClassifyAssetCategory(relPath string) string {
	clean := strings.ReplaceAll(relPath, "\\", "/")
	if strings.HasPrefix(clean, "assets/") {
		rest := strings.TrimPrefix(clean, "assets/")
		if slashIdx := strings.IndexByte(rest, '/'); slashIdx > 0 {
			sub := rest[:slashIdx]
			switch sub {
			case AssetCategoryImages, AssetCategoryPDFs, AssetCategoryWord,
				AssetCategoryExcel, AssetCategoryPowerPoint, AssetCategoryAudio, AssetCategoryHTML, AssetCategoryOther:
				return sub
			}
		}
	}
	return AssetCategoryForFilename(clean)
}
