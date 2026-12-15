package adapter

import (
    "encoding/base64"
    "encoding/json"
    "errors"
    "strings"
    "unicode/utf8"
)

// The broker and native adapters use the same validated request and error codes.
var ErrTurn=errors.New("NATIVE_TURN_FAILED")
var ErrTurnTransport=errors.New("NATIVE_TURN_TRANSPORT_FAILED")
var ErrTurnProtocol=errors.New("NATIVE_TURN_PROTOCOL_FAILED")
var ErrTurnProvider=errors.New("NATIVE_TURN_PROVIDER_FAILED")
var ErrTurnIncomplete=errors.New("NATIVE_TURN_INCOMPLETE")
type TurnModel struct{Provider string `json:"provider"`;ID string `json:"id"`}
type TurnImage struct{Type string `json:"type"`;MIME string `json:"mimeType"`;Data string `json:"data"`}
type TurnRequest struct{Images []TurnImage `json:"images,omitempty"`;Text string `json:"text"`;Model *TurnModel `json:"model,omitempty"`;Catalog string `json:"catalog"`}
type TurnResult struct{Text string `json:"text"`;Usage json.RawMessage `json:"usage"`}
func ValidateTurn(r *TurnRequest)error{if !validTurn(r){return ErrTurn};return nil}
func validTurn(r *TurnRequest)bool{
    if r==nil||len(r.Images)>8||!utf8.ValidString(r.Text)||len(r.Text)>262144||strings.TrimSpace(r.Text)==""||len(r.Catalog)>65536{return false};imageBytes:=0;for _,image:=range r.Images{imageBytes+=len(image.Data);if image.Type!="image"||imageBytes>196608||(image.MIME!="image/png"&&image.MIME!="image/jpeg"&&image.MIME!="image/webp"&&image.MIME!="image/gif"){return false};raw,e:=base64.StdEncoding.DecodeString(image.Data);if e!=nil||len(raw)==0{return false}};if r.Model!=nil&&(r.Model.Provider==""||r.Model.ID==""||len(r.Model.Provider)>256||len(r.Model.ID)>256){return false};var tools []struct{Name string};if json.Unmarshal([]byte(r.Catalog),&tools)!=nil||tools==nil||len(tools)>128{return false};seen:=map[string]bool{};for _,tool:=range tools{if tool.Name==""||len(tool.Name)>64||seen[tool.Name]{return false};seen[tool.Name]=true};return true
}
