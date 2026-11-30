package main

import "testing"

func TestMountReadOnly(t *testing.T) {
	args, err := mountArgs("demo:中文目录", "W:", "C:/cache")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range args {
		if a == "--read-only" {
			found = true
		}
	}
	if !found {
		t.Fatal("必须只读挂载")
	}
	for _, item := range [][2]string{{"--config=x", "W:"}, {"demo:", "C:"}, {"demo:", "W:/foo"}, {"demo:\nabc", "W:"}} {
		if _, err := mountArgs(item[0], item[1], "cache"); err == nil {
			t.Fatalf("接受无效参数 %q", item)
		}
	}
}
