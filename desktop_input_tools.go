package main

import (
 "context"
 "errors"
 "strings"
 "unicode/utf8"
)

func executeClickMouse(ctx context.Context, raw string) (interface{}, error) {
 var args struct { X int `json:"x"`; Y int `json:"y"`; Button string `json:"button"` }
 if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
 if args.Button == "" { args.Button = "left" }
 if args.Button != "left" && args.Button != "right" { return nil, errors.New("разрешены только left и right") }
 if err := ctx.Err(); err != nil { return nil, err }
 if err := desktopClickAt(args.X, args.Y, args.Button); err != nil { return nil, err }
 return map[string]interface{}{"clicked":true,"x":args.X,"y":args.Y,"button":args.Button}, nil
}

func executeTypeText(ctx context.Context, raw string) (interface{}, error) {
 var args struct { Text string `json:"text"` }
 if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
 if !utf8.ValidString(args.Text) || strings.TrimSpace(args.Text) == "" || len([]rune(args.Text)) > 500 {
  return nil, errors.New("текст должен содержать от 1 до 500 символов UTF-8")
 }
 for _, r := range args.Text { if r < 32 || r == 127 { return nil, errors.New("управляющие символы и горячие клавиши запрещены") } }
 if err := ctx.Err(); err != nil { return nil, err }
 if err := desktopTypeUnicode(args.Text); err != nil { return nil, err }
 return map[string]interface{}{"typed_characters":len([]rune(args.Text))}, nil
}
