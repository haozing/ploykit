package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"myproduct/internal/sticker"
)

// ---- P0-3：.env 装载判存在性 + 生产真通道门槛 ----

func TestLoadDotEnvBackfillsMissingOnly(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"),
		[]byte("HIAPI_API_KEY=from-dotenv\nPUBLIC_BASE_URL=from-dotenv\n"), 0o644))
	t.Chdir(dir)

	// 未设置 → 从 .env 回填。
	require.NoError(t, os.Unsetenv("HIAPI_API_KEY"))
	loadDotEnv("HIAPI_API_KEY")
	assert.Equal(t, "from-dotenv", os.Getenv("HIAPI_API_KEY"))

	// 显式置空 = 操作者的表达：绝不回填（LookupEnv 判存在性）。
	t.Setenv("PUBLIC_BASE_URL", "")
	loadDotEnv("PUBLIC_BASE_URL")
	_, exists := os.LookupEnv("PUBLIC_BASE_URL")
	require.True(t, exists)
	assert.Equal(t, "", os.Getenv("PUBLIC_BASE_URL"), "显式置空绝不被 .env 回填")
}

func TestLoadDotEnvNeverOverridesRealValue(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"),
		[]byte("HIAPI_API_KEY=from-dotenv\n"), 0o644))
	t.Chdir(dir)
	t.Setenv("HIAPI_API_KEY", "from-env")
	loadDotEnv("HIAPI_API_KEY")
	assert.Equal(t, "from-env", os.Getenv("HIAPI_API_KEY"), "真实环境变量优先")
}

func TestStickerRealGate(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"dev 无门槛", nil, false},
		{"PUBLIC_BASE_URL 非空", map[string]string{"PUBLIC_BASE_URL": "https://example.com"}, true},
		{"PUBLIC_BASE_URL 空白不算配置", map[string]string{"PUBLIC_BASE_URL": "   "}, false},
		{"STICKER_REQUIRE_REAL=1", map[string]string{"STICKER_REQUIRE_REAL": "1"}, true},
		{"STICKER_REQUIRE_REAL=0", map[string]string{"STICKER_REQUIRE_REAL": "0"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, k := range []string{"PUBLIC_BASE_URL", "STICKER_REQUIRE_REAL"} {
				t.Setenv(k, "")
				os.Unsetenv(k)
			}
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			assert.Equal(t, c.want, stickerRealGate(os.Getenv))
		})
	}
}

func TestResolveStickerChannel(t *testing.T) {
	log := slog.Default()
	t.Run("dev 缺 key：fake 降级不报错", func(t *testing.T) {
		t.Setenv("HIAPI_API_KEY", "")
		require.NoError(t, os.Unsetenv("HIAPI_API_KEY"))
		gen, _, _, err := resolveStickerChannel(t.TempDir(), os.Getenv, log)
		require.NoError(t, err)
		assert.IsType(t, &sticker.FakeSheetGenerator{}, gen)
	})

	t.Run("生产门槛缺 key：fail-fast", func(t *testing.T) {
		t.Setenv("HIAPI_API_KEY", "")
		require.NoError(t, os.Unsetenv("HIAPI_API_KEY"))
		t.Setenv("PUBLIC_BASE_URL", "https://example.com")
		_, _, _, err := resolveStickerChannel(t.TempDir(), os.Getenv, log)
		require.Error(t, err, "PUBLIC_BASE_URL 已配置时 key 缺失必须拒绝启动")
	})

	t.Run("STICKER_REQUIRE_REAL=1 缺 key：fail-fast", func(t *testing.T) {
		t.Setenv("HIAPI_API_KEY", "")
		require.NoError(t, os.Unsetenv("HIAPI_API_KEY"))
		t.Setenv("STICKER_REQUIRE_REAL", "1")
		_, _, _, err := resolveStickerChannel(t.TempDir(), os.Getenv, log)
		require.Error(t, err)
	})

	t.Run("key 就绪：真管线适配器（不发任何调用）", func(t *testing.T) {
		// 哑值仅用于装配（NewFromEnv 只读环境变量，不发网络请求）；
		// 本测试绝不触发任何真实付费调用。
		t.Setenv("HIAPI_API_KEY", "test-dummy-not-a-real-key")
		t.Setenv("PUBLIC_BASE_URL", "")
		require.NoError(t, os.Unsetenv("STICKER_REQUIRE_REAL"))
		gen, _, docs, err := resolveStickerChannel(t.TempDir(), os.Getenv, log)
		require.NoError(t, err)
		_, isAdapter := gen.(pipelineAdapters)
		assert.True(t, isAdapter, "key 就绪应装配 pipeline 适配器")
		_, isAdapterDocs := docs.(pipelineAdapters)
		assert.True(t, isAdapterDocs)
	})

	t.Run("显式置空压过 .env 的 key：dev fake（联动 loadDotEnv 契约）", func(t *testing.T) {
		// loadDotEnv 的 LookupEnv 语义保证显式 HIAPI_API_KEY= 不会被 .env
		// 回填——这里只断言装配读取到的确实是空（fake 通道）。
		t.Setenv("HIAPI_API_KEY", "")
		require.NoError(t, os.Unsetenv("STICKER_REQUIRE_REAL"))
		t.Setenv("PUBLIC_BASE_URL", "")
		_, _, _, err := resolveStickerChannel(t.TempDir(), os.Getenv, log)
		require.NoError(t, err)
	})
}
