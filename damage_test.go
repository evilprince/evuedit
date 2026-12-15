package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDamagePython emulates the Python runner: it records one result per image
// and creates an "annotated" file for each. Images whose name contains "bad"
// report an error instead.
func fakeDamagePython(t *testing.T) string {
	t.Helper()
	script := `#!/bin/sh
shift # drop damage_infer.py path
out=; res=; files=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --weights|--conf) shift 2 ;;
    --out-dir) out=$2; shift 2 ;;
    --result) res=$2; shift 2 ;;
    *) files="$files|$1"; shift ;;
  esac
done
i=0; sep=
printf '{"model":"fake.pt","images":[' > "$res"
IFS='|'
for f in $files; do
  [ -n "$f" ] || continue
  case "$f" in
    *bad*) printf '%s{"file":"%s","error":"cannot read image"}' "$sep" "$f" >> "$res" ;;
    *) printf 'JPG' > "$out/$i.jpg"
       printf '%s{"file":"%s","width":640,"height":480,"annotated":"%s/%s.jpg","detections":[{"class":"scratch","confidence":0.5,"bbox":[1,2,3,4]},{"class":"dent","confidence":0.9,"bbox":[10,20,30,40]},{"class":"scratch","confidence":0.7,"bbox":[5,6,7,8]}]}' "$sep" "$f" "$out" "$i" >> "$res" ;;
  esac
  sep=,; i=$((i+1))
done
printf ']}' >> "$res"
`
	path := filepath.Join(t.TempDir(), "python")
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func damageEnv(t *testing.T) (home, weights string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("EVU_DAMAGE_PYTHON", fakeDamagePython(t))
	weights = filepath.Join(t.TempDir(), "trained.pt")
	if err := os.WriteFile(weights, bytes.Repeat([]byte("x"), 8192), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EVU_DAMAGE_WEIGHTS", weights)
	return home, weights
}

func writePhoto(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("img"), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDamageSingleFile(t *testing.T) {
	home, _ := damageEnv(t)
	photo := writePhoto(t, t.TempDir(), "car.jpg")
	var out, errb bytes.Buffer
	if err := (damageTool{}).Run([]string{"--file", photo, "--output", "car1"}, &out, &errb); err != nil {
		t.Fatalf("%v\n%s", err, errb.String())
	}
	raw, err := os.ReadFile(filepath.Join(home, "evueditout", "car1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report damageReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Summary["scratch"] != 2 || report.Summary["dent"] != 1 || len(report.Detections) != 3 {
		t.Fatalf("bad summary: %+v", report)
	}
	if report.Detections[0].Class != "dent" || report.Detections[0].Confidence != 0.9 {
		t.Fatalf("detections must be sorted by confidence: %+v", report.Detections)
	}
	if !report.RequiresHumanReview || report.Disclaimer == "" || report.Image.Width != 640 || report.AnnotatedImage != "car1-annotated.jpg" || report.ConfidenceThreshold != 0.25 {
		t.Fatalf("bad report fields: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(home, "evueditout", "car1-annotated.jpg")); err != nil {
		t.Fatal("annotated image missing")
	}
	if !strings.Contains(out.String(), "3 detection(s): 1 dent, 2 scratch") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestDamageFolderWithOneFailure(t *testing.T) {
	home, _ := damageEnv(t)
	dir := t.TempDir()
	writePhoto(t, dir, "a.jpg")
	writePhoto(t, dir, "bad.png")
	writePhoto(t, dir, "notes.txt")
	var out, errb bytes.Buffer
	if err := (damageTool{}).Run([]string{"--input-dir", dir}, &out, &errb); err != nil {
		t.Fatalf("%v\n%s", err, errb.String())
	}
	if _, err := os.Stat(filepath.Join(home, "evueditout", "a-damage.json")); err != nil {
		t.Fatal("a-damage.json missing")
	}
	if _, err := os.Stat(filepath.Join(home, "evueditout", "bad-damage.json")); err == nil {
		t.Fatal("failed image must not produce a report")
	}
	if !strings.Contains(errb.String(), "Failed bad.png: cannot read image") || !strings.Contains(out.String(), "Processed 1 of 2 images") {
		t.Fatalf("stdout=%q stderr=%q", out.String(), errb.String())
	}
}

func TestDamageSingleFileFailureIsError(t *testing.T) {
	damageEnv(t)
	photo := writePhoto(t, t.TempDir(), "bad.jpg")
	if err := (damageTool{}).Run([]string{"--file", photo, "--output", "x"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error when the only image fails")
	}
}

func TestDamageNeverOverwrites(t *testing.T) {
	damageEnv(t)
	photo := writePhoto(t, t.TempDir(), "car.jpg")
	args := []string{"--file", photo, "--output", "dup"}
	if err := (damageTool{}).Run(args, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	err := (damageTool{}).Run(args, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("want already-exists error, got %v", err)
	}
}

func TestDamageValidation(t *testing.T) {
	damageEnv(t)
	dir := t.TempDir()
	photo := writePhoto(t, dir, "car.jpg")
	txt := writePhoto(t, dir, "car.txt")
	cases := map[string][]string{
		"no input":        {},
		"both inputs":     {"--file", photo, "--input-dir", dir, "--output", "x"},
		"missing output":  {"--file", photo},
		"dir with output": {"--input-dir", dir, "--output", "x"},
		"bad conf low":    {"--file", photo, "--output", "x", "--conf", "0"},
		"bad conf high":   {"--file", photo, "--output", "x", "--conf", "2"},
		"bad extension":   {"--file", txt, "--output", "x"},
		"path in output":  {"--file", photo, "--output", "../evil"},
		"missing file":    {"--file", filepath.Join(dir, "none.jpg"), "--output", "x"},
		"empty folder":    {"--input-dir", t.TempDir()},
	}
	for name, args := range cases {
		if err := (damageTool{}).Run(args, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestDamageMissingRuntimeAndWeights(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("EVU_DAMAGE_PYTHON", "")
	t.Setenv("EVU_DAMAGE_VENV", "")
	t.Setenv("EVU_DAMAGE_WEIGHTS", "")
	photo := writePhoto(t, t.TempDir(), "car.jpg")
	err := (damageTool{}).Run([]string{"--file", photo, "--output", "x"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "install-evudamage.sh") {
		t.Fatalf("want install hint, got %v", err)
	}
	t.Setenv("EVU_DAMAGE_PYTHON", fakeDamagePython(t))
	err = (damageTool{}).Run([]string{"--file", photo, "--output", "x"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "weights") {
		t.Fatalf("want missing weights error, got %v", err)
	}
}

func TestDamageRejectsGitLFSPointer(t *testing.T) {
	damageEnv(t)
	pointer := filepath.Join(t.TempDir(), "trained.pt")
	os.WriteFile(pointer, []byte("version https://git-lfs.github.com/spec/v1\noid sha256:abc\nsize 40000000\n"), 0644)
	photo := writePhoto(t, t.TempDir(), "car.jpg")
	err := (damageTool{}).Run([]string{"--file", photo, "--output", "x", "--weights", pointer}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "LFS pointer") {
		t.Fatalf("want LFS pointer error, got %v", err)
	}
}

func TestDamageExpandsTildePaths(t *testing.T) {
	home, _ := damageEnv(t)
	photos := filepath.Join(home, "photos")
	if err := os.MkdirAll(photos, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(photos, "car.jpg"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if err := (damageTool{}).Run([]string{"--file", "~/photos/car.jpg", "--output", "tilde"}, &out, &errOut); err != nil {
		t.Fatalf("~ path not expanded: %v\n%s", err, errOut.String())
	}
	if _, err := os.Stat(filepath.Join(home, "evueditout", "tilde.json")); err != nil {
		t.Fatalf("report missing: %v", err)
	}
	if got := expandTilde("~other/x"); got != "~other/x" {
		t.Fatalf("~name must be left alone, got %q", got)
	}
	if got := expandTilde("/abs/x"); got != "/abs/x" {
		t.Fatalf("absolute path changed: %q", got)
	}
}
