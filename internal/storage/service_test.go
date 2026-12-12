package storage

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/webp"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

// 合成图片只用于验证真实解码路径，不依赖外部素材文件。
func encodePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 200, G: 100, B: 50, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// webpFixture 是 x/image 测试素材中最小的一张真实 WebP 图片。
func webpFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/avatar.webp")
	if err != nil {
		t.Skip("缺少 WebP 测试素材")
	}
	return data
}

// pngWithDeclaredSize 生成一张只在 IHDR 中声明尺寸的 PNG，用于验证像素上限在完整解码前生效。
func pngWithDeclaredSize(t *testing.T, width, height int) []byte {
	t.Helper()
	data := encodePNG(t, 1, 1)
	binary.BigEndian.PutUint32(data[16:20], uint32(width))
	binary.BigEndian.PutUint32(data[20:24], uint32(height))
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func multipartFile(t *testing.T, name string, data []byte) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/upload", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if err := request.ParseMultipartForm(4 << 20); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = request.MultipartForm.RemoveAll() })
	return request.MultipartForm.File["file"][0]
}

func TestInspectAvatarAcceptsRealImages(t *testing.T) {
	cases := []struct {
		name, file, contentType, extension string
		data                               []byte
	}{
		{"png", "avatar.png", "image/png", "png", encodePNG(t, 8, 8)},
		{"jpeg", "avatar.jpg", "image/jpeg", "jpg", encodeJPEG(t, 8, 8)},
		{"webp", "avatar.webp", "image/webp", "webp", webpFixture(t)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			info, data, err := inspectAvatar(multipartFile(t, testCase.file, testCase.data))
			if err != nil {
				t.Fatalf("合法图片被拒绝：%v", err)
			}
			if info.contentType != testCase.contentType || info.extension != testCase.extension || !bytes.Equal(data, testCase.data) {
				t.Fatal("图片格式或内容识别错误")
			}
		})
	}
}

func TestInspectAvatarRejectsSpoofedContent(t *testing.T) {
	pngData := encodePNG(t, 4, 4)
	cases := map[string][]byte{
		"空文件":   {},
		"纯文本":   []byte("not an image at all"),
		"截断PNG": pngData[:len(pngData)/2],
		"改后缀":   []byte("GIF89a"),
		"零字节填充": make([]byte, 64),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := inspectAvatar(multipartFile(t, "avatar.png", data)); err == nil {
				t.Fatal("伪造图片内容未被拒绝")
			} else if !strings.Contains(err.Error(), "头像必须是有效的") {
				t.Fatalf("错误提示不符合契约：%v", err)
			}
		})
	}
	// 声称是 PNG 的 WebP 必须按真实内容判定，而不是按后缀。
	info, _, err := inspectAvatar(multipartFile(t, "avatar.png", webpFixture(t)))
	if err != nil || info.contentType != "image/webp" {
		t.Fatal("未按实际图片内容判定格式")
	}
}

func TestInspectAvatarEnforcesSizeAndPixels(t *testing.T) {
	if _, _, err := inspectAvatar(multipartFile(t, "big.png", append(encodePNG(t, 2, 2), make([]byte, maxAvatarBytes)...))); err == nil {
		t.Fatal("超过 2MB 的图片未被拒绝")
	}
	// 4001 x 4000 = 16,004,000 像素，超过 1600 万上限；只改 IHDR 声明尺寸，避免真实分配 16M 像素内存。
	if _, _, err := inspectAvatar(multipartFile(t, "wide.png", pngWithDeclaredSize(t, 4001, 4000))); err == nil {
		t.Fatal("超过像素上限的图片未被拒绝")
	}
}

func TestNormalizeSpaceAndDomain(t *testing.T) {
	space, err := normalizeSpace("atlas-avatars", "cn-hangzhou", "https://files.example.com/")
	if err != nil || space.RegionID != "oss-cn-hangzhou" || space.AccessDomain == nil || *space.AccessDomain != "https://files.example.com" {
		t.Fatalf("地域或域名规范化错误：%v %+v", err, space)
	}
	if _, err := normalizeSpace("atlas-avatars", "oss-ap-southeast-1", ""); err != nil {
		t.Fatal("带 oss- 前缀的合法地域被拒绝")
	}
	for _, region := range []string{"mars-north-1", "", "cn-hangzhou "} {
		if _, err := normalizeSpace("atlas-avatars", region, ""); err == nil {
			t.Fatalf("非法地域 %q 未被拒绝", region)
		}
	}
	for _, bucket := range []string{"Atlas", "a", "-atlas", "atlas-", "atlas_bucket", strings.Repeat("a", 64)} {
		if _, err := normalizeSpace(bucket, "cn-hangzhou", ""); err == nil {
			t.Fatalf("非法 Bucket %q 未被拒绝", bucket)
		}
	}
	for _, domain := range []string{"http://files.example.com", "https://files.example.com/path", "https://user:pass@files.example.com", "https://files.example.com?x=1", "https://files.example.com#frag", "https://files.example.com:8443"} {
		if _, err := normalizeDomain(&domain); err == nil {
			t.Fatalf("非法域名 %q 未被拒绝", domain)
		}
	}
	for _, domain := range []string{"https://files.example.com", "https://FILES.example.com/", "https://files.example.com:443"} {
		normalized, err := normalizeDomain(&domain)
		if err != nil || normalized == nil || *normalized != "https://files.example.com" {
			t.Fatalf("合法域名 %q 未规范化：%v", domain, err)
		}
	}
	ipv6 := "https://[::1]"
	if normalized, err := normalizeDomain(&ipv6); err != nil || normalized == nil || *normalized != "https://[::1]" {
		t.Fatalf("IPv6 域名未保留方括号：%v", err)
	}
	if normalized, err := normalizeDomain(nil); err != nil || normalized != nil {
		t.Fatal("空域名应清除自定义域名")
	}
	empty := "   "
	if normalized, err := normalizeDomain(&empty); err != nil || normalized != nil {
		t.Fatal("空白域名应视为未设置")
	}
}

func TestValidCredential(t *testing.T) {
	for _, value := range []string{"LTAIexample", "!-~"} {
		if !validCredential(value) {
			t.Fatalf("合法凭据 %q 被拒绝", value)
		}
	}
	for _, value := range []string{"", "密钥", "with space", strings.Repeat("a", 129)} {
		if validCredential(value) {
			t.Fatalf("非法凭据 %q 被接受", value)
		}
	}
}

// 路径穿越必须被拦截，防止 storage_key 逃逸上传根目录。
func TestLocalPathRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	service := &Service{root: root}
	if _, err := service.localPath("avatars/ok.png"); err != nil {
		t.Fatalf("合法路径被拒绝：%v", err)
	}
	for _, key := range []string{"../escape.png", "avatars/../../escape.png"} {
		if _, err := service.localPath(key); err == nil {
			t.Fatalf("路径 %q 未被拦截", key)
		}
	}
	// 绝对路径被 Join 重新锚定到根目录内，不会读取根目录之外的文件。
	if path, err := service.localPath("/etc/passwd"); err != nil || path != filepath.Join(root, "etc/passwd") {
		t.Fatalf("绝对路径未锚定到上传根目录：%v %q", err, path)
	}
}

// 上传时的真实解码必须拒绝只有 PNG 头、尺寸合法但像素数据损坏的文件。
func TestInspectAvatarRejectsCorruptBody(t *testing.T) {
	valid := encodePNG(t, 32, 32)
	corrupt := append([]byte{}, valid...)
	for i := len(corrupt) - 40; i < len(corrupt); i++ {
		corrupt[i] ^= 0xff
	}
	if _, _, err := inspectAvatar(multipartFile(t, "corrupt.png", corrupt)); err == nil {
		t.Fatal("损坏的图片数据未被拒绝")
	}
}

// 超大页码必须在解析阶段被拒绝，不能溢出后回落到第一页。
func TestPaginationRejectsOverflowingPage(t *testing.T) {
	values := url.Values{}
	values.Set("page", "9223372036854775807")
	values.Set("pageSize", "100")
	if _, _, err := pagination(values); err == nil {
		t.Fatal("超出 int32 的页码未被拒绝")
	}
	values.Set("page", "1")
	values.Set("pageSize", "100")
	if page, size, err := pagination(values); err != nil || page != 1 || size != 100 {
		t.Fatalf("合法分页被拒绝：%d %d %v", page, size, err)
	}
}

func TestStorageFailureKeepsOriginalCause(t *testing.T) {
	cause := context.Canceled
	err := storageFailure(cause)
	var applicationError *apperr.Error
	if !errors.As(err, &applicationError) || applicationError.Status != 500 || !errors.Is(err, cause) {
		t.Fatal("存储失败必须保留底层原因并映射为 500")
	}
	if storageFailure(nil) != nil {
		t.Fatal("nil 错误不应转换为存储失败")
	}
}

// 使用真实 WebP 解码器验证受支持格式，避免只凭 RIFF 头误判。
func TestWebPDecodeConfigMatchesFormat(t *testing.T) {
	data := webpFixture(t)
	if _, err := webp.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("WebP 解码失败：%v", err)
	}
}
