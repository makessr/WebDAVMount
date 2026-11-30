package desktop

import "testing"

func TestMountIdentityRequiresBothConfigurationAndDrive(t *testing.T) {
	profiles := []Profile{{ID: "a", Drive: "Z:"}, {ID: "b", Drive: "Z:"}, {ID: "c", Drive: "Y:"}}
	result := map[string]any{"mountPoints": []any{map[string]any{"Fs": "a:", "MountPoint": "z:"}}}
	mounts, err := identifiedMounts(result, profiles)
	if err != nil || len(mounts) != 1 || mounts[0]["ProfileID"] != "a" {
		t.Fatal(mounts, err)
	}
	present, owned, err := connectionMountState(result, profiles[1])
	if err != nil || !present || owned {
		t.Fatal(present, owned, err)
	}
	result["mountPoints"] = []any{map[string]any{"fs": "a:", "mountPoint": "Y:"}}
	mounts, err = identifiedMounts(result, profiles)
	if err != nil || mounts[0]["ProfileID"] != "" {
		t.Fatal("wrong letter assigned", mounts, err)
	}
	result["mountPoints"] = []any{map[string]any{"Fs": "a:subfolder", "MountPoint": "Z:"}}
	_, owned, err = connectionMountState(result, profiles[0])
	if err != nil || owned {
		t.Fatal("nested fs accepted", owned, err)
	}
}

func TestMountIdentityRejectsAmbiguousOrMissingMetadata(t *testing.T) {
	for _, result := range []map[string]any{{}, {"mountPoints": []any{"bad"}}, {"mountPoints": []any{map[string]any{"MountPoint": "Z:"}}}, {"mountPoints": []any{map[string]any{"Fs": "a:"}}}} {
		if _, err := identifiedMounts(result, nil); err == nil {
			t.Fatal("invalid state accepted", result)
		}
	}
	entry := map[string]any{"Fs": "a:", "MountPoint": "Z:"}
	if _, _, err := connectionMountState(map[string]any{"mountPoints": []any{entry, entry}}, Profile{ID: "a", Drive: "Z:"}); err == nil {
		t.Fatal("duplicate point accepted")
	}
}

func TestWritableMountIdentityRequiresValidCacheEpoch(t *testing.T) {
	p := Profile{ID: "one", Drive: "W:"}
	another := Profile{ID: "other", Drive: "W:"}
	legacy := writableProfile(p, "").ID
	const epoch = "1234567890abcdef1234567890abcdef"
	for _, item := range []struct {
		fs    string
		owned bool
	}{
		{legacy + ":", true},
		{writableProfile(p, epoch).remoteFS(), true},
		{writableProfile(another, epoch).remoteFS(), false},
		{legacy + "-" + epoch + ":unexpected-path", false},
		{legacy + "-bad:", false},
		{legacy + "-" + epoch + "-bad:", false},
	} {
		state := map[string]any{"mountPoints": []any{map[string]any{"MountPoint": "W:", "Fs": item.fs}}}
		present, owned, err := connectionMountState(state, p)
		if err != nil || !present || owned != item.owned {
			t.Errorf("unexpected ownership for %q: present=%v owned=%v err=%v", item.fs, present, owned, err)
		}
	}
}
