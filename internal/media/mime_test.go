package media

import "testing"

func TestSniffContentTypes(t *testing.T) {
	cases := []struct {
		name string
		head []byte
		want string
	}{
		{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0}, "image/jpeg"},
		{"png", []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, "image/png"},
		{"gif", []byte("GIF89a"), "image/gif"},
		{"webp", append([]byte("RIFF\x00\x00\x00\x00WEBP"), []byte("VP8 ")...), "image/webp"},
		{"mp4", []byte{0, 0, 0, 16, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, "video/mp4"},
		{"unknown", []byte("hello"), ""},
	}
	for _, c := range cases {
		if got := Sniff(c.head); got != c.want {
			t.Errorf("%s: Sniff = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestClassOfIsCaseInsensitiveAndIgnoresParameters(t *testing.T) {
	if got := ClassOf("IMAGE/JPEG; charset=binary"); got != ClassImage {
		t.Fatalf("ClassOf = %v, want ClassImage", got)
	}
	if got := ClassOf("video/mp4"); got != ClassVideo {
		t.Fatalf("ClassOf = %v, want ClassVideo", got)
	}
	if got := ClassOf("application/octet-stream"); got != ClassUnknown {
		t.Fatalf("ClassOf = %v, want ClassUnknown", got)
	}
}

func TestFromExtension(t *testing.T) {
	cases := map[string]string{
		"note.txt":    "text/plain",
		"shot.JPG":    "image/jpeg",
		"clip.mp4":    "video/mp4",
		"archive.bin": DefaultContentType,
		"noext":       "",
		"":            "",
	}
	for name, want := range cases {
		if got := FromExtension(name); got != want {
			t.Errorf("FromExtension(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestSniffVideoContainers(t *testing.T) {
	ts := make([]byte, 376)
	ts[0], ts[188] = 0x47, 0x47
	asf := []byte{0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}
	oggVideo := append([]byte("OggS"), []byte("\x80theora")...)
	oggAudio := []byte("OggS\x00\x02\x00\x00")
	cases := []struct {
		name string
		head []byte
		want string
	}{
		{"Ogg Theora", oggVideo, "video/ogg"},
		{"Ogg audio", oggAudio, "audio/ogg"},
		{"ASF/WMV", asf, "video/x-ms-wmv"},
		{"MPEG program stream", []byte{0x00, 0x00, 0x01, 0xBA, 0x21, 0x00}, "video/mpeg"},
		{"MPEG transport stream", ts, "video/mp2t"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Sniff(tc.head); got != tc.want {
				t.Fatalf("Sniff = %q, want %q", got, tc.want)
			}
			wantClass := ClassVideo
			if tc.want == "audio/ogg" {
				wantClass = ClassAudio
			}
			if gotClass := ClassOf(tc.want); gotClass != wantClass {
				t.Fatalf("ClassOf(%q) = %v, want %v", tc.want, gotClass, wantClass)
			}
		})
	}
}

func TestSniffFallbackAndContainerPriority(t *testing.T) {
	for _, input := range []string{"", "hello", `{"a":1}`, "<!doctype html><title>example</title>"} {
		if got := Sniff([]byte(input)); got != "" {
			t.Errorf("%q: unexpected %q", input, got)
		}
	}
	head := make([]byte, SniffLength)
	copy(head, "GIF89a")
	head[188] = 0x47
	if got := Sniff(head); got != "image/gif" {
		t.Errorf("GIF misclassified as %q", got)
	}
	copy(head, "OggS")
	if got := Sniff(append(head, []byte("\x80theora")...)); got != "audio/ogg" {
		t.Errorf("read beyond prefix: %s", got)
	}
}
