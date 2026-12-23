//go:build windows
// +build windows

package main

import (
	"errors"
	"bytes"
	"image"
	"image/png"
	"strings"
	"syscall"
	"unsafe"
	"runtime"
	"unicode/utf16"
 "sync"
 "time"
)

type desktopWindowInfo struct {
	HWND uintptr `json:"hwnd"`
	PID uint32 `json:"pid"`
	Process string `json:"process"`
	Title string `json:"title"`
	Left int32 `json:"left"`
	Top int32 `json:"top"`
	Right int32 `json:"right"`
	Bottom int32 `json:"bottom"`
	Foreground bool `json:"foreground"`
}

type desktopRect struct { Left, Top, Right, Bottom int32 }

var (
	desktopUser32 = syscall.NewLazyDLL("user32.dll")
	desktopEnumWindows = desktopUser32.NewProc("EnumWindows")
	desktopIsWindowVisible = desktopUser32.NewProc("IsWindowVisible")
	desktopGetWindowTextLength = desktopUser32.NewProc("GetWindowTextLengthW")
	desktopGetWindowText = desktopUser32.NewProc("GetWindowTextW")
	desktopGetWindowRect = desktopUser32.NewProc("GetWindowRect")
	desktopGetWindowThreadProcessID = desktopUser32.NewProc("GetWindowThreadProcessId")
	desktopGetForegroundWindow = desktopUser32.NewProc("GetForegroundWindow")
	desktopGetSystemMetrics = desktopUser32.NewProc("GetSystemMetrics")
)

// enumerateDesktopWindows is read-only. It reports visible top-level windows only.
func enumerateDesktopWindows() ([]desktopWindowInfo, error) {
	processes, err := enumerateProcesses()
	if err != nil { return nil, err }
	processNames := make(map[uint32]string, len(processes))
	for _, p := range processes { processNames[p.PID] = p.Name }
	foreground, _, _ := desktopGetForegroundWindow.Call()
	windows := make([]desktopWindowInfo, 0, 32)
	callback := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if len(windows) >= 128 { return 0 }
		visible, _, _ := desktopIsWindowVisible.Call(hwnd)
		if visible == 0 { return 1 }
		length, _, _ := desktopGetWindowTextLength.Call(hwnd)
		if length == 0 || length > 512 { return 1 }
		buffer := make([]uint16, int(length)+1)
		read, _, _ := desktopGetWindowText.Call(hwnd, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
		title := strings.TrimSpace(syscall.UTF16ToString(buffer[:read]))
		if title == "" { return 1 }
		var pid uint32
		desktopGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		var rect desktopRect
		ok, _, _ := desktopGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
		if ok == 0 { return 1 }
		windows = append(windows, desktopWindowInfo{
			HWND: hwnd, PID: pid, Process: processNames[pid], Title: title,
			Left: rect.Left, Top: rect.Top, Right: rect.Right, Bottom: rect.Bottom,
			Foreground: hwnd == foreground,
		})
		return 1
	})
	ok, _, callErr := desktopEnumWindows.Call(callback, 0)
	if ok == 0 && callErr != syscall.Errno(0) && len(windows) == 0 { return nil, callErr }
	return windows, nil
}

func desktopScreenInfo() (map[string]interface{}, error) {
	width, _, _ := desktopGetSystemMetrics.Call(0)
	height, _, _ := desktopGetSystemMetrics.Call(1)
	if width == 0 || height == 0 { return nil, errors.New("не удалось определить размер рабочего стола") }
	foreground, _, _ := desktopGetForegroundWindow.Call()
	var pid uint32
	if foreground != 0 { desktopGetWindowThreadProcessID.Call(foreground, uintptr(unsafe.Pointer(&pid))) }
	return map[string]interface{}{
		"width": int(width), "height": int(height),
		"foreground_hwnd": foreground, "foreground_pid": pid,
	}, nil
}


var desktopMessageBox = desktopUser32.NewProc("MessageBoxW")

func showStartupError(message string) {
	text, err := syscall.UTF16PtrFromString(message)
	if err != nil { return }
	caption, err := syscall.UTF16PtrFromString("Win7 AI Chat")
	if err != nil { return }
	desktopMessageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(caption)), 0x10)
}

type desktopBitmapInfoHeader struct {
 Size uint32
 Width int32
 Height int32
 Planes uint16
 BitCount uint16
 Compression uint32
 SizeImage uint32
 XPelsPerMeter int32
 YPelsPerMeter int32
 ClrUsed uint32
 ClrImportant uint32
}
type desktopBitmapInfo struct {
 Header desktopBitmapInfoHeader
 Colors [1]uint32
}
var desktopGDI32 = syscall.NewLazyDLL("gdi32.dll")
var (
 desktopCreateCompatibleDC = desktopGDI32.NewProc("CreateCompatibleDC")
 desktopCreateCompatibleBitmap = desktopGDI32.NewProc("CreateCompatibleBitmap")
 desktopSelectObject = desktopGDI32.NewProc("SelectObject")
 desktopStretchBlt = desktopGDI32.NewProc("StretchBlt")
 desktopGetDIBits = desktopGDI32.NewProc("GetDIBits")
 desktopDeleteObject = desktopGDI32.NewProc("DeleteObject")
 desktopDeleteDC = desktopGDI32.NewProc("DeleteDC")
 desktopSetStretchBltMode = desktopGDI32.NewProc("SetStretchBltMode")
 desktopReleaseDC = desktopUser32.NewProc("ReleaseDC")
)

// captureDesktopPNG captures the interactive user's desktop without writing it to disk.
func captureDesktopPNG() ([]byte, int, int, error) {
 sw, _, _ := desktopGetSystemMetrics.Call(0)
 sh, _, _ := desktopGetSystemMetrics.Call(1)
 if sw == 0 || sh == 0 { return nil, 0, 0, errors.New("не удалось определить размер рабочего стола") }
 width, height := int(sw), int(sh)
 scale := 1.0
 if float64(width) > 1600 { scale = 1600 / float64(width) }
 if float64(height)*scale > 900 { scale = 900 / float64(height) }
 outW, outH := int(float64(width)*scale), int(float64(height)*scale)
 if outW < 1 || outH < 1 || outW*outH > 1600*900 { return nil, 0, 0, errors.New("недопустимый размер снимка экрана") }
 getDC := desktopUser32.NewProc("GetDC")
 screenDC, _, _ := getDC.Call(0)
 if screenDC == 0 { return nil, 0, 0, errors.New("GetDC failed") }
 defer desktopReleaseDC.Call(0, screenDC)
 memoryDC, _, _ := desktopCreateCompatibleDC.Call(screenDC)
 if memoryDC == 0 { return nil, 0, 0, errors.New("CreateCompatibleDC failed") }
 defer desktopDeleteDC.Call(memoryDC)
 bitmap, _, _ := desktopCreateCompatibleBitmap.Call(screenDC, uintptr(outW), uintptr(outH))
 if bitmap == 0 { return nil, 0, 0, errors.New("CreateCompatibleBitmap failed") }
 defer desktopDeleteObject.Call(bitmap)
 previous, _, _ := desktopSelectObject.Call(memoryDC, bitmap)
 if previous == 0 { return nil, 0, 0, errors.New("SelectObject failed") }
 desktopSetStretchBltMode.Call(memoryDC, 4)
 copied, _, _ := desktopStretchBlt.Call(memoryDC, 0, 0, uintptr(outW), uintptr(outH), screenDC, 0, 0, sw, sh, 0x00CC0020|0x40000000)
 desktopSelectObject.Call(memoryDC, previous)
 if copied == 0 { return nil, 0, 0, errors.New("StretchBlt failed to capture desktop") }
 pixels := make([]byte, outW*outH*4)
 info := desktopBitmapInfo{Header: desktopBitmapInfoHeader{
  Size:uint32(unsafe.Sizeof(desktopBitmapInfoHeader{})), Width:int32(outW), Height:-int32(outH),
  Planes:1, BitCount:32, Compression:0, SizeImage:uint32(len(pixels)),
 }}
 lines, _, _ := desktopGetDIBits.Call(memoryDC, bitmap, 0, uintptr(outH), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&info)), 0)
 if lines == 0 { return nil, 0, 0, errors.New("GetDIBits failed") }
 rgba := image.NewRGBA(image.Rect(0,0,outW,outH))
 for i:=0;i<len(pixels);i+=4 { rgba.Pix[i],rgba.Pix[i+1],rgba.Pix[i+2],rgba.Pix[i+3]=pixels[i+2],pixels[i+1],pixels[i],255 }
 var output bytes.Buffer
 if err:=png.Encode(&output,rgba);err!=nil{return nil,0,0,err}
 if output.Len()>8*1024*1024{return nil,0,0,errors.New("снимок экрана превышает лимит 8 МиБ")}
 return output.Bytes(),outW,outH,nil
}


type overlayPaintStruct struct { HDC uintptr; Erase int32; Paint desktopRect; Restore int32; IncUpdate int32; Reserved [32]byte }
type overlayWindowClass struct {
 Size uint32; Style uint32; WndProc uintptr; ClsExtra int32; WndExtra int32
 Instance uintptr; Icon uintptr; Cursor uintptr; Background uintptr
 MenuName *uint16; ClassName *uint16; SmallIcon uintptr
}
type overlayMessage struct { Hwnd uintptr; Message uint32; WParam uintptr; LParam uintptr; Time uint32; Point struct{X,Y int32}; Private uint32 }
var (
 overlayOnce sync.Once
 overlayReady = make(chan error,1)
 overlayLock sync.Mutex
 overlayHWND uintptr
 overlayUser32 = syscall.NewLazyDLL("user32.dll")
 overlayKernel32 = syscall.NewLazyDLL("kernel32.dll")
 overlayGDI32 = syscall.NewLazyDLL("gdi32.dll")
 overlayRegisterClass = overlayUser32.NewProc("RegisterClassExW")
 overlayCreateWindow = overlayUser32.NewProc("CreateWindowExW")
 overlayDefWindowProc = overlayUser32.NewProc("DefWindowProcW")
 overlaySetLayered = overlayUser32.NewProc("SetLayeredWindowAttributes")
 overlayShowWindow = overlayUser32.NewProc("ShowWindow")
 overlaySetWindowPos = overlayUser32.NewProc("SetWindowPos")
 overlayInvalidateRect = overlayUser32.NewProc("InvalidateRect")
 overlayUpdateWindow = overlayUser32.NewProc("UpdateWindow")
 overlayGetMessage = overlayUser32.NewProc("GetMessageW")
 overlayTranslateMessage = overlayUser32.NewProc("TranslateMessage")
 overlayDispatchMessage = overlayUser32.NewProc("DispatchMessageW")
 overlayBeginPaint = overlayUser32.NewProc("BeginPaint")
 overlayEndPaint = overlayUser32.NewProc("EndPaint")
 overlayFillRect = overlayUser32.NewProc("FillRect")
 overlayCreateBrush = overlayGDI32.NewProc("CreateSolidBrush")
 overlayCreatePen = overlayGDI32.NewProc("CreatePen")
 overlaySelectObject = overlayGDI32.NewProc("SelectObject")
 overlayEllipse = overlayGDI32.NewProc("Ellipse")
 overlayMoveTo = overlayGDI32.NewProc("MoveToEx")
 overlayLineTo = overlayGDI32.NewProc("LineTo")
 overlayDeleteObject = overlayGDI32.NewProc("DeleteObject")
 overlayGetModuleHandle = overlayKernel32.NewProc("GetModuleHandleW")
 overlayWndProc uintptr
)

func overlayWindowProcedure(hwnd uintptr, message uintptr, wparam, lparam uintptr) uintptr {
 if message == 0x000F { // WM_PAINT
  var ps overlayPaintStruct
  hdc,_,_:=overlayBeginPaint.Call(hwnd,uintptr(unsafe.Pointer(&ps)))
  brush,_,_:=overlayCreateBrush.Call(0x00FF00FF)
  rect:=desktopRect{0,0,48,48}
  overlayFillRect.Call(hdc,uintptr(unsafe.Pointer(&rect)),brush)
  overlayDeleteObject.Call(brush)
  pen,_,_:=overlayCreatePen.Call(0,3,0x0000FFFF)
  old,_,_:=overlaySelectObject.Call(hdc,pen)
  overlayEllipse.Call(hdc,8,8,40,40)
  overlayMoveTo.Call(hdc,24,1,0)
  overlayLineTo.Call(hdc,24,47)
  overlayMoveTo.Call(hdc,1,24,0)
  overlayLineTo.Call(hdc,47,24)
  overlaySelectObject.Call(hdc,old)
  overlayDeleteObject.Call(pen)
  overlayEndPaint.Call(hwnd,uintptr(unsafe.Pointer(&ps)))
  return 0
 }
 if message==0x0014 { return 1 } // WM_ERASEBKGND
 result,_,_:=overlayDefWindowProc.Call(hwnd,uintptr(message),wparam,lparam)
 return result
}

func overlayMessageLoop() {
 runtime.LockOSThread()
 className,_:=syscall.UTF16PtrFromString("Win7AIOverlayCursor")
 overlayWndProc=syscall.NewCallback(overlayWindowProcedure)
 instance,_,_:=overlayGetModuleHandle.Call(0)
 brush,_,_:=overlayCreateBrush.Call(0x00FF00FF)
 class:=overlayWindowClass{Size:uint32(unsafe.Sizeof(overlayWindowClass{})),WndProc:overlayWndProc,Instance:instance,Background:brush,ClassName:className}
 atom,_,_:=overlayRegisterClass.Call(uintptr(unsafe.Pointer(&class)))
 if atom==0 { overlayReady<-errors.New("не удалось зарегистрировать класс overlay-курсора"); return }
 title,_:=syscall.UTF16PtrFromString("AI target cursor")
 hwnd,_,_:=overlayCreateWindow.Call(
  0x00080000|0x00000020|0x00000008|0x00000080|0x08000000, // layered, transparent, topmost, tool window, no activate
  uintptr(unsafe.Pointer(className)),uintptr(unsafe.Pointer(title)),
  0x80000000,0,0,48,48,0,0,instance,0,
 )
 if hwnd==0 { overlayReady<-errors.New("не удалось создать overlay-курсор"); return }
 overlaySetLayered.Call(hwnd,0x00FF00FF,0,1) // color-key transparency
 overlayLock.Lock();overlayHWND=hwnd;overlayLock.Unlock()
 overlayReady<-nil
 var msg overlayMessage
 for {
  result,_,_:=overlayGetMessage.Call(uintptr(unsafe.Pointer(&msg)),0,0,0)
  if int32(result)<=0 { break }
  overlayTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
  overlayDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
 }
}

func ensureOverlayCursor() (uintptr,error) {
 overlayOnce.Do(func(){go overlayMessageLoop()})
 select {
 case err:=<-overlayReady:
  if err!=nil{return 0,err}
 case <-time.After(5*time.Second):
  return 0,errors.New("тайм-аут запуска overlay-курсора")
 default:
 }
 overlayLock.Lock();hwnd:=overlayHWND;overlayLock.Unlock()
 if hwnd==0 {
  select { case err:=<-overlayReady: if err!=nil{return 0,err}; case <-time.After(5*time.Second):return 0,errors.New("overlay-курсор не запустился") }
  overlayLock.Lock();hwnd=overlayHWND;overlayLock.Unlock()
 }
 if hwnd==0{return 0,errors.New("окно overlay-курсора недоступно")}
 return hwnd,nil
}

func showOverlayCursorAt(x,y int) error {
 info,err:=desktopScreenInfo();if err!=nil{return err}
 width:=info["width"].(int);height:=info["height"].(int)
 if x<0||y<0||x>=width||y>=height{return errors.New("координаты overlay-курсора за пределами экрана")}
 hwnd,err:=ensureOverlayCursor();if err!=nil{return err}
 overlaySetWindowPos.Call(hwnd,^uintptr(0),uintptr(x-24),uintptr(y-24),48,48,0x0010|0x0040)
 overlayInvalidateRect.Call(hwnd,0,1)
 overlayUpdateWindow.Call(hwnd)
 return nil
}
func hideOverlayCursor() error {
 overlayLock.Lock();hwnd:=overlayHWND;overlayLock.Unlock()
 if hwnd==0{return nil}
 overlayShowWindow.Call(hwnd,0)
 return nil
}


type desktopMouseInput struct { Dx, Dy int32; MouseData, Flags, Time uint32; ExtraInfo uintptr }
type desktopInput struct { Type uint32; Data [32]byte }
func desktopInputSize() uintptr { if runtime.GOARCH == "386" { return 28 }; return 40 }
var desktopSendInput = desktopUser32.NewProc("SendInput")

func desktopClickAt(x, y int, button string) error {
 width, _, _ := desktopGetSystemMetrics.Call(0)
 height, _, _ := desktopGetSystemMetrics.Call(1)
 if width == 0 || height == 0 || x < 0 || y < 0 || x >= int(width) || y >= int(height) {
  return errors.New("координаты находятся за пределами рабочего стола")
 }
 dx := int32((int64(x)*65535)/int64(width-1))
 dy := int32((int64(y)*65535)/int64(height-1))
 var move desktopInput
 move.Type = 0
 mi := (*desktopMouseInput)(unsafe.Pointer(&move.Data[0]))
 mi.Dx, mi.Dy, mi.Flags = dx, dy, 0x0001|0x8000
 if sent, _, _ := desktopSendInput.Call(1, uintptr(unsafe.Pointer(&move)), desktopInputSize()); sent != 1 {
  return errors.New("Windows не приняла перемещение указателя")
 }
 var down, up desktopInput
 down.Type, up.Type = 0, 0
 downMI := (*desktopMouseInput)(unsafe.Pointer(&down.Data[0]))
 upMI := (*desktopMouseInput)(unsafe.Pointer(&up.Data[0]))
 if button == "right" { downMI.Flags, upMI.Flags = 0x0008, 0x0010 } else { downMI.Flags, upMI.Flags = 0x0002, 0x0004 }
 if sent, _, _ := desktopSendInput.Call(1, uintptr(unsafe.Pointer(&down)), desktopInputSize()); sent != 1 { return errors.New("Windows не приняла нажатие кнопки мыши") }
 if sent, _, _ := desktopSendInput.Call(1, uintptr(unsafe.Pointer(&up)), desktopInputSize()); sent != 1 { return errors.New("Windows не приняла отпускание кнопки мыши") }
 return nil
}

type desktopKeyboardInput struct { Vk, Scan uint16; Flags, Time uint32; ExtraInfo uintptr }
func desktopTypeUnicode(value string) error {
 for _, unit := range utf16.Encode([]rune(value)) {
  var down, up desktopInput
  down.Type, up.Type = 1, 1
  d := (*desktopKeyboardInput)(unsafe.Pointer(&down.Data[0]))
  u := (*desktopKeyboardInput)(unsafe.Pointer(&up.Data[0]))
  d.Scan, d.Flags = unit, 0x0004
  u.Scan, u.Flags = unit, 0x0004|0x0002
  if sent, _, _ := desktopSendInput.Call(1, uintptr(unsafe.Pointer(&down)), desktopInputSize()); sent != 1 { return errors.New("Windows не приняла Unicode-ввод") }
  if sent, _, _ := desktopSendInput.Call(1, uintptr(unsafe.Pointer(&up)), desktopInputSize()); sent != 1 { return errors.New("Windows не приняла отпускание Unicode-клавиши") }
 }
 return nil
}
