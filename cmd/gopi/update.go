package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopi/internal/storage"
)

// Set only by the release build. Never accept an update source from a workspace.
var releaseVersion, releaseRepo, releaseSigner string

type releaseAsset struct {
	Name   string
	Digest string
	Size   int64
}
type releaseInfo struct {
	Tag        string `json:"tag_name"`
	Prerelease bool
	Draft      bool
	Assets     []releaseAsset
}

var stableTag = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

func newer(tag, current string) bool {
	a, b := stableTag.FindStringSubmatch(tag), stableTag.FindStringSubmatch("v"+current)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return false
}

const maxInstaller = 256 << 20

func (r releaseInfo) installer() (releaseAsset, error) {
	for _, a := range r.Assets {
		if a.Name == "goPi-Setup-"+strings.TrimPrefix(r.Tag, "v")+"-x64.exe" && a.Size > 0 && a.Size <= maxInstaller && regexp.MustCompile("^sha256:[a-f0-9]{64}$").MatchString(a.Digest) {
			return a, nil
		}
	}
	return releaseAsset{}, errors.New("未找到带 SHA-256 摘要的 x64 安装包")
}

func copyInstaller(w io.Writer, body io.Reader, a releaseAsset) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(body, a.Size+1))
	if err != nil {
		return err
	}
	if n != a.Size || fmt.Sprintf("sha256:%x", h.Sum(nil)) != a.Digest {
		return errors.New("安装包大小或摘要不匹配")
	}
	return nil
}

func fetchUpdate(url string) (io.ReadCloser, error) {
	client := http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		h := req.URL.Hostname()
		if len(via) > 5 || req.URL.Scheme != "https" || !(h == "github.com" || h == "api.github.com" || strings.HasSuffix(h, ".githubusercontent.com")) {
			return errors.New("更新地址不受信任")
		}
		return nil
	}}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("GitHub HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

func runUpdate(mode string) error {
	if !regexp.MustCompile("^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$").MatchString(releaseRepo) || releaseVersion == "" {
		return errors.New("此构建未绑定 GitHub 发布仓库，请使用新版安装包手动升级。")
	}
	body, err := fetchUpdate("https://api.github.com/repos/" + releaseRepo + "/releases/latest")
	if err != nil {
		return err
	}
	defer body.Close()
	var r releaseInfo
	if err = json.NewDecoder(io.LimitReader(body, 2<<20)).Decode(&r); err != nil {
		return err
	}
	if r.Draft || r.Prerelease || !stableTag.MatchString(r.Tag) {
		return errors.New("没有可用的稳定版信息")
	}
	if !newer(r.Tag, releaseVersion) {
		updateNotice(mode, "当前已是最新版本 "+releaseVersion)
		return nil
	}
	page := "https://github.com/" + releaseRepo + "/releases/tag/" + r.Tag
	if storage.Portable || mode == "-check-update" || releaseSigner == "" {
		updateNotice(mode, "发现新版本 "+r.Tag+"，请从发布页手动下载。\n"+page)
		return nil
	}
	a, err := r.installer()
	if err != nil {
		return err
	}
	if mode == "-update-ui" && !confirmUpdate("下载并安装 "+r.Tag+"？请先保存工作。安装程序将更新安装版，便携版请手动替换。") {
		return nil
	}
	bin, err := fetchUpdate("https://github.com/" + releaseRepo + "/releases/download/" + r.Tag + "/" + a.Name)
	if err != nil {
		return err
	}
	defer bin.Close()
	f, err := os.CreateTemp("", "goPi-update-*.exe")
	if err != nil {
		return err
	}
	started := false
	defer func() {
		if !started {
			os.Remove(f.Name())
		}
	}()
	err = copyInstaller(f, bin, a)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	err = applyInstaller(f.Name(), releaseSigner)
	started = err == nil
	return err
}
