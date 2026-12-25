package tts

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/providers"
)

const (
	maxTTSResponseBytes = 64 << 20 // 64 MiB cap on TTS response payloads
	maxTTSErrorBytes    = 64 << 10 // 64 KiB cap on TTS error bodies
)

type TTSProvider interface {
	Name() string
	Synthesize(ctx context.Context, text string) (io.ReadCloser, error)
}

type ttsAudioMetaProvider interface {
	AudioFileMeta() (fileExt string, contentType string)
}

type registeredTTS struct {
	model   *config.ModelConfig
	clients []TTSProvider
}

func (t *registeredTTS) Name() string { return t.clients[0].Name() }
func (t *registeredTTS) Synthesize(ctx context.Context, text string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := t.model.CheckBinding(config.PurposeTTS); err != nil {
		return nil, err
	}
	p := t.clients[t.model.Account.Next(len(t.clients))]
	return p.Synthesize(ctx, text)
}

func providerFromModelConfig(mc *config.ModelConfig) TTSProvider {
	if mc == nil || providers.UseProblem(mc, config.PurposeTTS) != "" {
		return nil
	}
	if mc.Account != nil {
		keys := make([]string, 0, max(1, len(mc.APIKeys)))
		for _, k := range mc.APIKeys {
			if k != nil && strings.TrimSpace(k.String()) != "" {
				keys = append(keys, strings.TrimSpace(k.String()))
			}
		}
		if len(keys) == 0 {
			keys = []string{""}
		}
		clients := make([]TTSProvider, 0, len(keys))
		var sharedHTTP *http.Client
		for _, key := range keys {
			p := ttsTransport(mc, key)
			switch typed := p.(type) {
			case *MimoTTSProvider:
				if sharedHTTP == nil {
					sharedHTTP = typed.httpClient
				} else {
					typed.httpClient = sharedHTTP
				}
			case *OpenAITTSProvider:
				if sharedHTTP == nil {
					sharedHTTP = typed.httpClient
				} else {
					typed.httpClient = sharedHTTP
				}
			}
			clients = append(clients, p)
		}
		return &registeredTTS{model: mc, clients: clients}
	}
	if mc.APIKey() == "" {
		return nil
	}
	return ttsTransport(mc, mc.APIKey())
}

func ttsTransport(mc *config.ModelConfig, key string) TTSProvider {
	protocol, modelID := providers.ExtractProtocol(mc)
	if modelID == "" {
		modelID = strings.TrimSpace(mc.Model)
	}

	timeout := time.Duration(mc.RequestTimeout) * time.Second
	if protocol == "mimo" {
		client := NewMimoTTSProvider(key, providers.ResolveAPIBase(mc), modelID, mc.Proxy)
		if timeout > 0 {
			client.httpClient.Timeout = timeout
		}
		return client
	}
	client := NewOpenAITTSProviderWithOptions(key, providers.ResolveAPIBase(mc), mc.Proxy, modelID, openAITTSOptionsFromModelConfig(mc))
	if timeout > 0 {
		client.httpClient.Timeout = timeout
	}
	return client
}

func openAITTSOptionsFromModelConfig(mc *config.ModelConfig) OpenAITTSOptions {
	options := OpenAITTSOptions{}
	if mc == nil || mc.ExtraBody == nil {
		return options
	}

	if voice, ok := mc.ExtraBody["voice"].(string); ok {
		options.Voice = strings.TrimSpace(voice)
	}
	if responseFormat, ok := mc.ExtraBody["response_format"].(string); ok {
		options.ResponseFormat = strings.TrimSpace(responseFormat)
	}
	return options
}

func DetectTTS(cfg *config.Config) TTSProvider {
	if cfg == nil {
		return nil
	}

	if modelName := strings.TrimSpace(cfg.Voice.TTSModelName); modelName != "" {
		if mc, err := cfg.GetModelConfig(modelName); err == nil {
			if provider := providerFromModelConfig(mc); provider != nil {
				return provider
			}
		}
		if cfg.HasRegistry() {
			return nil
		}
	}
	for _, mc := range cfg.ModelList {
		if mc == nil {
			continue
		}
		if mc.Account != nil {
			if p := providerFromModelConfig(mc); p != nil {
				return p
			}
			continue
		}
		if strings.Contains(strings.ToLower(mc.Model), "tts") && mc.APIKey() != "" {
			if provider := providerFromModelConfig(mc); provider != nil {
				return provider
			}
		}
	}
	return nil
}

// SynthesizeAndStore synthesizes text to speech and registers it in the media store, returning the media reference.
func SynthesizeAndStore(
	ctx context.Context,
	provider TTSProvider,
	store media.MediaStore,
	text string,
	filename string,
	channel string,
	chatID string,
) (string, error) {
	if provider == nil {
		return "", fmt.Errorf("tts provider is not configured")
	}
	if store == nil {
		return "", fmt.Errorf("media store not configured")
	}
	if channel == "" || chatID == "" {
		return "", fmt.Errorf("no target channel/chat available")
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("text is required")
	}

	stream, err := provider.Synthesize(ctx, text)
	if err != nil {
		return "", fmt.Errorf("tts synthesize failed: %w", err)
	}
	defer stream.Close()

	fileExt := ".ogg"
	contentType := "audio/ogg"
	if provider.Name() == "mimo-tts" {
		fileExt = ".mp3"
		contentType = "audio/mpeg"
	}
	if metaProvider, ok := stream.(ttsAudioMetaProvider); ok {
		if ext, ct := metaProvider.AudioFileMeta(); ext != "" && ct != "" {
			fileExt = ext
			contentType = ct
		}
	}

	file, err := media.CreateGeneratedFile(store, "tts-*"+fileExt)
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}

	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.Remove(file.Name())
		}
	}()

	_, err = io.Copy(file, stream)
	if err != nil {
		_ = file.Close()
		return "", fmt.Errorf("failed to write tts audio: %w", err)
	}

	err = file.Close()
	if err != nil {
		return "", fmt.Errorf("failed to close tts audio file: %w", err)
	}

	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = fmt.Sprintf("tts-%d%s", time.Now().Unix(), fileExt)
	}

	ext := strings.ToLower(filepath.Ext(filename))
	if ext == "" {
		filename += fileExt
	} else if ext != fileExt {
		filename = strings.TrimSuffix(filename, filepath.Ext(filename)) + fileExt
	}

	scope := fmt.Sprintf("tool:send_tts:%s:%s:%d", channel, chatID, time.Now().UnixNano())
	ref, err := store.Store(file.Name(), media.MediaMeta{
		Filename:    filename,
		ContentType: contentType,
		Source:      "tool:send_tts",
	}, scope)
	if err != nil {
		return "", fmt.Errorf("failed to register audio: %w", err)
	}
	removeTemp = false

	return ref, nil
}
