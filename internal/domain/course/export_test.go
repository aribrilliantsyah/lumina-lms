package course

import "archive/zip"

// Test hooks for the external test package.
var (
	ShareMissingEnrollments             = shareMissingEnrollments
	ImportCourseZip                     = importCourseZip
	IsSafeZipMember                     = isSafeZipMember
	AssetFileURL                        = assetFileURL
	AssetMemberPath                     = assetMemberPath
	AssetIsPrivate                      = assetIsPrivate
	UpdateCourseStatistics              = updateCourseStatistics
	SendNotificationForPublishedCourses = sendNotificationForPublishedCourses
)

// ValidateAssetNames runs validateAssets over members of size 1.
func ValidateAssetNames(names []string) error {
	var fs []*zip.File
	for _, n := range names {
		fs = append(fs, &zip.File{FileHeader: zip.FileHeader{Name: n, UncompressedSize64: 1}})
	}
	return validateAssets(fs)
}

// MaxArchiveMembers is the member cap.
func MaxArchiveMembers() int { return maxArchiveMembers }

// SetMaxArchiveBytes lowers the expansion cap; the returned func restores it.
func SetMaxArchiveBytes(n int64) func() {
	old := maxArchiveBytes
	maxArchiveBytes = n
	return func() { maxArchiveBytes = old }
}

// SetMaxArchiveJSONBytes lowers the JSON member cap; the returned func restores it.
func SetMaxArchiveJSONBytes(n int64) func() {
	old := maxArchiveJSONBytes
	maxArchiveJSONBytes = n
	return func() { maxArchiveJSONBytes = old }
}
