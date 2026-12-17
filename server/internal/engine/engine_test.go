package engine

import (
	"reflect"
	"testing"
)

func TestInsert(t *testing.T) {
	r := Rule{Kind: "insert", Enabled: true, Config: map[string]string{
		"text": "PRE-", "where": "start",
	}}
	res, _ := Apply([]Rule{r}, "photo.jpg")
	if res.NewName != "PRE-photo.jpg" {
		t.Errorf("insert start = %q", res.NewName)
	}
}

func TestRemoveText(t *testing.T) {
	r := Rule{Kind: "remove", Enabled: true, Config: map[string]string{
		"text": "神", "which": "text",
	}}
	res, _ := Apply([]Rule{r}, "六神合体.mp4")
	if res.NewName != "六合体.mp4" {
		t.Errorf("remove text = %q", res.NewName)
	}
}

func TestReplace(t *testing.T) {
	r := Rule{Kind: "replace", Enabled: true, Config: map[string]string{
		"from": "WEB-DL", "to": "1080p",
	}}
	res, _ := Apply([]Rule{r}, "Show.WEB-DL.mkv")
	if res.NewName != "Show.1080p.mkv" {
		t.Errorf("replace = %q", res.NewName)
	}
}

func TestCaseLower(t *testing.T) {
	r := Rule{Kind: "case", Enabled: true, Config: map[string]string{"mode": "lower"}}
	res, _ := Apply([]Rule{r}, "HELLO World.TXT")
	if res.NewName != "hello world.TXT" {
		t.Errorf("case lower = %q", res.NewName)
	}
}

func TestCaseUpper(t *testing.T) {
	r := Rule{Kind: "case", Enabled: true, Config: map[string]string{"mode": "upper"}}
	res, _ := Apply([]Rule{r}, "abc 123.txt")
	if res.NewName != "ABC 123.txt" {
		t.Errorf("case upper = %q", res.NewName)
	}
}

func TestSerialize(t *testing.T) {
	r := Rule{Kind: "serialize", Enabled: true, Config: map[string]string{
		"start": "1", "pad": "3", "step": "1", "where": "start", "__counter": "0",
	}}
	res, _ := Apply([]Rule{r}, "photo.jpg")
	if res.NewName != "001photo.jpg" {
		t.Errorf("serialize = %q", res.NewName)
	}
}

func TestChainOrder(t *testing.T) {
	rules := []Rule{
		{Kind: "remove", Enabled: true, Config: map[string]string{"text": " ", "which": "text"}},
		{Kind: "insert", Enabled: true, Config: map[string]string{"text": "[x]", "where": "end"}},
	}
	res, _ := Apply(rules, "my file.png")
	if res.NewName != "myfile[x].png" {
		t.Errorf("chain = %q", res.NewName)
	}
}

func TestSplitExt(t *testing.T) {
	base, ext := splitExt("archive.tar.gz")
	if base != "archive.tar" || ext != ".gz" {
		t.Errorf("splitExt = %q %q", base, ext)
	}
	if !reflect.DeepEqual(base, "archive.tar") {
		t.Error("splitExt base mismatch")
	}
}
