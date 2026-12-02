package apps

import (
	"os"

	"howett.net/plist"
)

// BundleMeta stores metadata decoded from an app Info.plist file.
type BundleMeta struct {
	BundleID     string `plist:"CFBundleIdentifier"`
	Name         string `plist:"CFBundleName"`
	DisplayName  string `plist:"CFBundleDisplayName"`
	ShortVersion string `plist:"CFBundleShortVersionString"`
	Executable   string `plist:"CFBundleExecutable"`
}

// ReadInfoPlist decodes an XML or binary Info.plist file into BundleMeta.
func ReadInfoPlist(path string) (BundleMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return BundleMeta{}, err
	}
	defer f.Close()

	var meta BundleMeta
	dec := plist.NewDecoder(f)
	if err := dec.Decode(&meta); err != nil {
		return BundleMeta{}, err
	}
	return meta, nil
}
