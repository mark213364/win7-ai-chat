package main

import (
 "context"
 "errors"
 "strings"
)

func executeDownloadVerifiedInstaller(ctx context.Context, raw string) (interface{}, error) {
 var args struct { URL string `json:"url"`; SHA256 string `json:"sha256"` }
 if err := decodeStrictArguments(raw,&args); err != nil { return nil,err }
 if err := ctx.Err(); err != nil { return nil,err }
 path,err:=downloadVerifiedInstaller(ctx,args.URL,args.SHA256)
 if err!=nil{return nil,err}
 return map[string]interface{}{"path":path,"sha256":strings.ToLower(args.SHA256),"status":"quarantined","executed":false},nil
}

func executeInspectQuarantinedInstaller(ctx context.Context, raw string) (interface{}, error) {
 var args struct { Path string `json:"path"` }
 if err:=decodeStrictArguments(raw,&args);err!=nil{return nil,err}
 if err:=ctx.Err();err!=nil{return nil,err}
 return inspectQuarantinedInstaller(args.Path)
}

func executeRunQuarantinedInstaller(ctx context.Context, raw string) (interface{}, error) {
 var args struct { Path string `json:"path"`; ExpectedSHA256 string `json:"expected_sha256"` }
 if err:=decodeStrictArguments(raw,&args);err!=nil{return nil,err}
 if len(args.ExpectedSHA256)!=64{return nil,errors.New("требуется SHA-256 из 64 символов")}
 if err:=ctx.Err();err!=nil{return nil,err}
 pid,hash,err:=runQuarantinedInstaller(args.Path,args.ExpectedSHA256)
 if err!=nil{return nil,err}
 return map[string]interface{}{"pid":pid,"sha256":hash,"started":true},nil
}
