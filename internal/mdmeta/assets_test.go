package mdmeta

import "testing"

func TestAssetCategoryForFilename(t *testing.T) {
	cases := map[string]string{
		"photo.png":   AssetCategoryImages,
		"photo.JPEG":  AssetCategoryImages,
		"anim.gif":    AssetCategoryImages,
		"pic.webp":    AssetCategoryImages,
		"vec.svg":     AssetCategoryImages,
		"doc.pdf":     AssetCategoryPDFs,
		"report.docx": AssetCategoryWord,
		"legacy.doc":  AssetCategoryWord,
		"sheet.xlsx":  AssetCategoryExcel,
		"old.xls":     AssetCategoryExcel,
		"data.csv":    AssetCategoryExcel,
		"deck.pptx":   AssetCategoryPowerPoint,
		"slides.ppt":  AssetCategoryPowerPoint,
		"voice.opus":  AssetCategoryAudio,
		"sound.wav":   AssetCategoryAudio,
		"song.mp3":    AssetCategoryAudio,
		"memo.m4a":    AssetCategoryAudio,
		"report.html": AssetCategoryHTML,
		"index.HTM":   AssetCategoryHTML,
		"archive.zip": AssetCategoryOther,
		"noext":       AssetCategoryOther,
		"readme.md":   AssetCategoryOther,
	}
	for name, want := range cases {
		if got := AssetCategoryForFilename(name); got != want {
			t.Errorf("AssetCategoryForFilename(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestIsKnownAssetExtension(t *testing.T) {
	if !IsKnownAssetExtension(".PNG") || !IsKnownAssetExtension(".opus") || !IsKnownAssetExtension(".csv") {
		t.Errorf("expected known asset extensions to return true")
	}
	if IsKnownAssetExtension(".md") || IsKnownAssetExtension(".zip") || IsKnownAssetExtension("") {
		t.Errorf("expected non-asset extensions to return false")
	}
}

func TestClassifyAssetCategory(t *testing.T) {
	cases := map[string]string{
		"assets/images/pic.unknown":   AssetCategoryImages,
		"assets\\pdfs\\file.bin":      AssetCategoryPDFs,
		"assets/word/a.txt":           AssetCategoryWord,
		"assets/excel/a.txt":          AssetCategoryExcel,
		"assets/powerpoint/a.txt":     AssetCategoryPowerPoint,
		"assets/audio/a.txt":          AssetCategoryAudio,
		"assets/html/report.bin":      AssetCategoryHTML,
		"assets/other/a.png":          AssetCategoryOther,
		"assets/unknown_dir/file.png": AssetCategoryImages,
		"notes/attached.pdf":          AssetCategoryPDFs,
		"notes/archive.zip":           AssetCategoryOther,
	}
	for relPath, want := range cases {
		if got := ClassifyAssetCategory(relPath); got != want {
			t.Errorf("ClassifyAssetCategory(%q) = %q, want %q", relPath, got, want)
		}
	}
}
