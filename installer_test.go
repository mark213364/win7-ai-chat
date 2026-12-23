package main

import (
 "context"
 "strings"
 "testing"
)

func TestInstallerURLAllowlist(t *testing.T) {
 cases:=[]struct{url string; ok bool}{
  {"https://github.com/vendor/app/releases/download/v1/setup.exe",true},
  {"https://download.microsoft.com/download/setup.exe",true},
  {"http://github.com/setup.exe",false},
  {"https://example.com/setup.exe",false},
  {"https://user:pass@github.com/setup.exe",false},
  {"https://github.com:8443/setup.exe",false},
 }
 for _,tc:=range cases { _,err:=validateInstallerURL(tc.url); if (err==nil)!=tc.ok { t.Errorf("validateInstallerURL(%q) err=%v",tc.url,err) } }
}

func TestInstallerDownloadRejectsInvalidHashBeforeNetwork(t *testing.T) {
 _,err:=downloadVerifiedInstaller(context.Background(),"https://github.com/a/b.exe","not-a-hash")
 if err==nil || !strings.Contains(err.Error(),"SHA-256") { t.Fatalf("expected SHA-256 validation error, got %v",err) }
}
