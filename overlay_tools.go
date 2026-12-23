package main
import("context";"errors")
func executeShowOverlayCursor(ctx context.Context,raw string)(interface{},error){
 var args struct{X int `json:"x"`;Y int `json:"y"`}
 if err:=decodeStrictArguments(raw,&args);err!=nil{return nil,err}
 if err:=ctx.Err();err!=nil{return nil,err}
 if err:=showOverlayCursorAt(args.X,args.Y);err!=nil{return nil,err}
 return map[string]interface{}{"visible":true,"x":args.X,"y":args.Y,"physical_mouse_moved":false},nil
}
func executeHideOverlayCursor(ctx context.Context,raw string)(interface{},error){
 var args map[string]interface{}
 if err:=decodeStrictArguments(raw,&args);err!=nil{return nil,err}
 if len(args)!=0{return nil,errors.New("инструмент не принимает аргументы")}
 if err:=ctx.Err();err!=nil{return nil,err}
 if err:=hideOverlayCursor();err!=nil{return nil,err}
 return map[string]interface{}{"visible":false},nil
}
