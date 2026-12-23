package main

import (
 "strings"
 "testing"
)

func TestGenericPluginURLRequiresPublicHTTPSHostname(t *testing.T) {
 bad:=[]string{"http://api.example.com","https://127.0.0.1","https://localhost","https://user:pass@example.com","https://example.com/a/../b"}
 for _,value:=range bad { if _,err:=validateGenericPluginURL(value);err==nil { t.Errorf("expected %q to be rejected",value) } }
 if _,err:=validateGenericPluginURL("https://api.example.com/v1");err!=nil { t.Fatalf("valid HTTPS URL rejected: %v",err) }
}

func TestPluginPathRejectsTraversalBeforeNetwork(t *testing.T) {
 _,err:=pluginHTTPRequest(nil,"github","GET","/repos/../secrets","")
 if err==nil || !strings.Contains(err.Error(),"переходы по каталогам") { t.Fatalf("expected traversal rejection, got %v",err) }
}
