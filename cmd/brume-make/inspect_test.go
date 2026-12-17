package main

import (
	"os"
	"strings"
	"testing"
)

func TestInspectModel(t *testing.T) {
	path := t.TempDir() + "/model.go"
	if err := os.WriteFile(path, []byte("package app\ntype Item struct{ ID int; Email string `gorm:\"size:80;not null;unique\"`; Secret string; Active bool }"), 0600); err != nil {
		t.Fatal(err)
	}
	fields, e := inspect("-model", path, "Item")
	if e != nil || strings.Join(fields, ",") != "email:email:required:unique:max=80,active:bool" {
		t.Fatal(fields, e)
	}
}
