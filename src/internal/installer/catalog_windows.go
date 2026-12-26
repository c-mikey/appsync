package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/appsync-project/appsync/internal/netutil"
)

func (j installJob) getCatalogPackage() (string, func(), error) {
	pkg := j.catalogPackage
	if !j.sourceCanAutoInstall() || j.targetDir != "" || j.version == "" || j.version != pkg.Version || pkg.ID != j.app.Source.WingetID {
		return "", nil, errors.New("安装信息已变更，请重新核对")
	}
	j.progress(j.channel, StatusResolving, 10, "正在复核厂商、版本和安装包摘要")
	ctx, cancel := context.WithTimeout(j.ctx, 22*time.Second)
	defer cancel()
	again, err := PreflightCatalog(ctx, j.app, pkg.Version, false, pkg.Target)
	if err != nil {
		return "", nil, err
	}
	if again != pkg {
		return "", nil, errors.New("厂商安装包已变更，请重新核对")
	}
	dir, cleanup, err := j.newDownloadDir()
	if err != nil {
		return "", nil, err
	}
	file := filepath.Join(dir, pkg.Name)
	if err = j.downloadCatalogFile(pkg, file); err != nil {
		cleanup()
		return "", nil, err
	}
	locked, err := lockVerifiedPackage(file, pkg.Digest)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	signer, err := verifiedSigner(j.ctx, file)
	if err == nil && !catalogSignerMatches(pkg.ID, signer) {
		err = errors.New("安装包签名与预期厂商不符，已停止")
	}
	if err != nil {
		locked.Close()
		cleanup()
		return "", nil, err
	}
	j.change(func(t *InstallTask) { t.Signer = signer })
	return file, func() { locked.Close(); cleanup() }, nil
}

func (j installJob) downloadCatalogFile(pkg CatalogPackage, file string) error {
	return j.downloadCatalogWithClients(pkg, file, netutil.AttemptClients(10*time.Minute))
}

func (j installJob) downloadCatalogWithClients(pkg CatalogPackage, file string, clients []netutil.NamedClient) error {
	req, err := catalogDownloadRequest(j.ctx, pkg)
	if err != nil {
		return err
	}
	j.progress(j.channel, StatusDownloading, 20, "正在从厂商网站下载 "+pkg.Name)
	if len(clients) == 1 {
		clients = append(clients, clients[0])
	}
	for i, candidate := range clients {
		if err := j.ctx.Err(); err != nil {
			return err
		}
		if i > 0 {
			j.progress(j.channel, StatusDownloading, 20, "连接中断，正在重新下载 "+pkg.Name)
		}
		client := *candidate.Client
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("厂商下载地址不可用 (HTTP %d)，请从官网核对", resp.StatusCode)
		}
		sum, err := j.saveResponse(resp, file, 0)
		if err != nil {
			if j.ctx.Err() != nil {
				return j.ctx.Err()
			}
			// saveResponse creates this file exclusively in an isolated job
			// directory. Never append to a partial file or retry a bad digest.
			// os.PathError also implements net.Error. Do not treat an existing
			// target or any filesystem failure as an interrupted connection.
			var networkErr *net.OpError
			if errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &networkErr) {
				if i+1 == len(clients) || os.Remove(file) != nil {
					return errors.New("下载中断，未能取得完整安装包，请稍后重试")
				}
				continue
			}
			return err
		}
		j.progress(j.channel, StatusVerifying, 83, "正在核验安装包摘要与 Windows 数字签名")
		if err := checkPackageDigest(pkg.Digest, sum); err != nil {
			return err
		}
		j.change(func(t *InstallTask) { t.SHA256 = sum })
		return nil
	}
	return errors.New("无法连接厂商下载网站，请稍后重试")
}
