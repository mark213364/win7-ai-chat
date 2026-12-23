package main

import (
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "net"
 "net/http"
 "net/url"
 "os"
 "path/filepath"
 "strings"
 "sync"
 "time"
)

type pluginSettings struct {
 GitHubToken string `json:"github_token"`
 CloudflareToken string `json:"cloudflare_token"`
 GenericBaseURL string `json:"generic_base_url"`
 GenericToken string `json:"generic_token"`
}
var (
 pluginConfig pluginSettings
 pluginConfigLock sync.RWMutex
 pluginConfigPath string
)

func initializePluginConfig(dir string) {
 pluginConfigPath=filepath.Join(dir,"plugins.dat")
 encrypted,err:=os.ReadFile(pluginConfigPath)
 if err!=nil{return}
 plain,err:=unprotectSecret(encrypted)
 if err!=nil{return}
 var cfg pluginSettings
 if json.Unmarshal(plain,&cfg)==nil { pluginConfig=cfg }
}

func savePluginSettings(cfg pluginSettings) error {
 if len(cfg.GitHubToken)>4096 || len(cfg.CloudflareToken)>4096 || len(cfg.GenericToken)>4096 {
  return errors.New("токен плагина слишком длинный")
 }
 if cfg.GenericBaseURL!="" {
  parsed,err:=validateGenericPluginURL(cfg.GenericBaseURL)
  if err!=nil{return err}
  cfg.GenericBaseURL=strings.TrimRight(parsed.String(),"/")
 }
 raw,err:=json.Marshal(cfg);if err!=nil{return err}
 encrypted,err:=protectSecret(raw);if err!=nil{return err}
 tmp:=pluginConfigPath+".tmp"
 if err:=os.WriteFile(tmp,encrypted,0600);err!=nil{return err}
 if err:=os.Rename(tmp,pluginConfigPath);err!=nil{_ = os.Remove(tmp);return err}
 pluginConfigLock.Lock();pluginConfig=cfg;pluginConfigLock.Unlock()
 return nil
}

func validateGenericPluginURL(raw string) (*url.URL,error) {
 parsed,err:=url.Parse(strings.TrimSpace(raw))
 if err!=nil || parsed.Scheme!="https" || parsed.Hostname()=="" || parsed.User!=nil || parsed.RawQuery!="" || parsed.Fragment!="" {
  return nil,errors.New("Generic REST требует HTTPS Base URL без логина, query и fragment")
 }
 if parsed.Port()!="" && parsed.Port()!="443" { return nil,errors.New("Generic REST разрешает только порт 443") }
 host:=strings.ToLower(strings.TrimSuffix(parsed.Hostname(),"."))
 if net.ParseIP(host)!=nil || host=="localhost" || strings.HasSuffix(host,".localhost") || strings.HasSuffix(host,".local") || strings.HasSuffix(host,".internal") { return nil,errors.New("Generic REST не принимает IP, localhost и локальные домены") }
 if strings.Contains(parsed.Path,"..") || strings.Contains(parsed.Path,"\\") { return nil,errors.New("недопустимый путь Base URL") }
 return parsed,nil
}

func pluginSnapshot() pluginSettings { pluginConfigLock.RLock(); defer pluginConfigLock.RUnlock(); return pluginConfig }

func pluginCatalog() []map[string]interface{} {
 cfg:=pluginSnapshot()
 return []map[string]interface{}{
  {"id":"github","name":"GitHub","base_url":"https://api.github.com","configured":cfg.GitHubToken!="","description":"GitHub REST API; чтение и ограниченные POST-запросы."},
  {"id":"cloudflare","name":"Cloudflare","base_url":"https://api.cloudflare.com/client/v4","configured":cfg.CloudflareToken!="","description":"Cloudflare API; чтение и ограниченные POST-запросы."},
  {"id":"generic_rest","name":"Generic REST","base_url":cfg.GenericBaseURL,"configured":cfg.GenericBaseURL!="" && cfg.GenericToken!="","description":"Пользовательский HTTPS API с закреплённым доменом."},
 }
}

func pluginCredentials(id string,cfg pluginSettings)(string,string,error) {
 switch id {
 case "github": return "https://api.github.com",cfg.GitHubToken,nil
 case "cloudflare": return "https://api.cloudflare.com/client/v4",cfg.CloudflareToken,nil
 case "generic_rest":
  if cfg.GenericBaseURL=="" { return "","",errors.New("сначала настройте Generic REST в менеджере плагинов") }
  return cfg.GenericBaseURL,cfg.GenericToken,nil
 default: return "","",errors.New("неизвестный плагин")
 }
}

func publicResolvedIP(host string)(net.IP,error) {
 ips,err:=net.LookupIP(host);if err!=nil{return nil,err}
 for _,ip:=range ips {
  if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
   return nil,errors.New("домен плагина разрешается в локальный или зарезервированный IP")
  }
 }
 if len(ips)==0{return nil,errors.New("DNS не вернул IP-адрес")}
 return ips[0],nil
}

func pluginHTTPRequest(ctx context.Context,id,method,path,body string)(interface{},error) {
 if method!="GET" && method!="POST" { return nil,errors.New("разрешены только GET и POST") }
 if !strings.HasPrefix(path,"/") || strings.HasPrefix(path,"//") || strings.Contains(path,"\\") {
  return nil,errors.New("путь API должен начинаться с одного / и не содержать обратных слешей")
 }
 parsedPath,err:=url.ParseRequestURI(path);if err!=nil || parsedPath.IsAbs() || parsedPath.Host!="" { return nil,errors.New("недопустимый путь API") }
 for _,part:=range strings.Split(parsedPath.Path,"/"){ if part==".." || part=="." { return nil,errors.New("переходы по каталогам запрещены") } }
 if method=="POST" && (len(body)>64*1024 || !json.Valid([]byte(body))) { return nil,errors.New("POST допускает только корректный JSON до 64 КиБ") }
 cfg:=pluginSnapshot()
 base,token,err:=pluginCredentials(id,cfg);if err!=nil{return nil,err}
 if token=="" { return nil,errors.New("для плагина не настроен API-токен") }
 baseURL,err:=url.Parse(base);if err!=nil{return nil,err}
 target,err:=baseURL.Parse(path);if err!=nil{return nil,err}
 if target.Scheme!="https" || !strings.EqualFold(target.Hostname(),baseURL.Hostname()) { return nil,errors.New("запрос за пределы домена плагина запрещён") }
 ip,err:=publicResolvedIP(target.Hostname());if err!=nil{return nil,err}
 port:=target.Port();if port==""{port="443"}
 dialer:=&net.Dialer{Timeout:10*time.Second,KeepAlive:30*time.Second}
 transport:=&http.Transport{Proxy:nil,TLSHandshakeTimeout:10*time.Second,ResponseHeaderTimeout:20*time.Second}
 transport.DialContext=func(ctx context.Context,network,address string)(net.Conn,error){
  return dialer.DialContext(ctx,network,net.JoinHostPort(ip.String(),port))
 }
 defer transport.CloseIdleConnections()
 client:=&http.Client{Transport:transport,Timeout:30*time.Second,CheckRedirect:func(req *http.Request,via []*http.Request)error{return http.ErrUseLastResponse}}
 req,err:=http.NewRequestWithContext(ctx,method,target.String(),strings.NewReader(body));if err!=nil{return nil,err}
 req.Header.Set("Accept","application/json")
 req.Header.Set("User-Agent","Win7-AI-Chat/1.0")
 req.Header.Set("Authorization","Bearer "+token)
 if method=="POST"{req.Header.Set("Content-Type","application/json")}
 resp,err:=client.Do(req);if err!=nil{return nil,err};defer resp.Body.Close()
 data,err:=io.ReadAll(io.LimitReader(resp.Body,1024*1024+1));if err!=nil{return nil,err}
 if len(data)>1024*1024{return nil,errors.New("ответ плагина превышает 1 МиБ")}
 return map[string]interface{}{"plugin":id,"status_code":resp.StatusCode,"body":string(data)},nil
}

func executePluginGet(ctx context.Context,raw string)(interface{},error){
 var args struct{Plugin string `json:"plugin"`;Path string `json:"path"`}
 if err:=decodeStrictArguments(raw,&args);err!=nil{return nil,err}
 return pluginHTTPRequest(ctx,args.Plugin,"GET",args.Path,"")
}
func executePluginPost(ctx context.Context,raw string)(interface{},error){
 var args struct{Plugin string `json:"plugin"`;Path string `json:"path"`;Body string `json:"body"`}
 if err:=decodeStrictArguments(raw,&args);err!=nil{return nil,err}
 return pluginHTTPRequest(ctx,args.Plugin,"POST",args.Path,args.Body)
}

func pluginSettingsStatus() map[string]interface{} {
 cfg:=pluginSnapshot()
 return map[string]interface{}{"plugins":pluginCatalog(),"github_token_set":cfg.GitHubToken!="","cloudflare_token_set":cfg.CloudflareToken!="","generic_token_set":cfg.GenericToken!=""}
}

func pluginSettingsError(err error) error { if err==nil{return nil};return fmt.Errorf("настройки плагинов: %w",err) }
