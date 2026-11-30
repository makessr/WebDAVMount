package desktop

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
)

func TestCacheAllocatedUsageForSparseAndRegularFiles(t *testing.T) {
	root := t.TempDir()
	normal := filepath.Join(root, "普通文件.bin")
	if err := os.WriteFile(normal, make([]byte, 7001), 0600); err != nil {
		t.Fatal(err)
	}
	allocated, err := fileAllocatedBytes(normal)
	if err != nil || allocated < 7001 {
		t.Fatalf("普通文件占用 %d: %v", allocated, err)
	}
	f, err := os.Create(filepath.Join(root, "稀疏缓存.bin"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var returned uint32
	if err = windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &returned, nil); err != nil {
		t.Fatal("测试卷无法创建稀疏文件", err)
	}
	const logical int64 = 64 << 20
	if err = f.Truncate(logical); err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt(make([]byte, 4096), logical-4096); err != nil {
		t.Fatal(err)
	}
	if err = f.Sync(); err != nil {
		t.Fatal(err)
	}
	sparse, err := fileAllocatedBytes(f.Name())
	if err != nil || sparse < 4096 || sparse >= logical {
		t.Fatalf("稀疏占用 %d，逻辑%d: %v", sparse, logical, err)
	}
	usage, err := scanCacheUsageContext(context.Background(), root, fileAllocatedBytes)
	if err != nil || usage.logical != logical+7001 || usage.files != 2 || usage.allocated != sparse+allocated || usage.allocationUnavailable {
		t.Fatalf("统计不正确: %+v %v", usage, err)
	}
	t.Logf("sparse logical=%d allocated=%d; regular allocated=%d", logical, sparse, allocated)
	s := &DesktopService{cacheRoot: root}
	info, err := s.CacheInfo()
	if err != nil || info.AllocatedBytes == nil || *info.AllocatedBytes != usage.allocated || info.AllocationWarning != "" {
		t.Fatalf("API未返回完整占用: %+v %v", info, err)
	}
}

func TestEmptyCacheHasZeroAllocatedBytes(t *testing.T) {
	s := &DesktopService{cacheRoot: t.TempDir()}
	info, err := s.CacheInfo()
	if err != nil || info.AllocatedBytes == nil || *info.AllocatedBytes != 0 || info.Files != 0 || info.LogicalBytes != 0 {
		t.Fatalf("空缓存统计: %+v %v", info, err)
	}
}

func TestCacheAllocationUnavailableAndCancellation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fixture"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	usage, err := scanCacheUsageContext(context.Background(), root, func(string) (int64, error) { return 0, errors.New("private-path") })
	if err != nil || !usage.allocationUnavailable || usage.logical != 4 || usage.files != 1 {
		t.Fatalf("占用不可用影响了逻辑统计: %+v %v", usage, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = scanCacheUsageContext(ctx, root, fileAllocatedBytes)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("未响应取消", err)
	}
	if _, err = fileAllocatedBytes(filepath.Join(root, "missing")); err == nil {
		t.Fatal("不存在文件未报错")
	}
}
