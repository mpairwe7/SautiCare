package asr

// Development and testing only. These pins identify a whisper.cpp
// quantization of OpenAI Whisper tiny, not Sunbird SALT and not any SSRA-CX
// artifact. Production identity stays Sunbird asr-whisper-large-v3-salt
// (docs/MODEL_CARD.md, ADR-0052).
const (
	DevRepoID     = "ggerganov/whisper.cpp"
	DevRevision   = "5359861c739e955e79d9a303bcbc70fb988958b1"
	DevFilename   = "ggml-tiny-q5_1.bin"
	DevSHA256     = "818710568da3ca15689e31a743197b520007872ff9576237bda97bd1b469c3d7"
	DevSizeBytes  = 32152673
	DevQuant      = "q5_1"
	DevEngine     = "whisper.cpp"
	DevFormatNote = "whisper.cpp ggml/GGUF-family quantized weights (.bin)"

	// Optional larger CPU pack for local English wiring checks. Still not SALT.
	DevBaseFilename  = "ggml-base-q5_1.bin"
	DevBaseSHA256    = "422f1ae452ade6f30a004d7e5c6a43195e4433bc370bf23fac9cc591f01a8898"
	DevBaseSizeBytes = 59707625

	// Production artifact named by the model card. Safetensors, gated, no
	// official GGUF. Not loaded by the DEV/TEST sidecar.
	ProdRepoID   = "Sunbird/asr-whisper-large-v3-salt"
	ProdRevision = "0f597078d4a057f164403aac9e79943703013346"

	DefaultListen = "127.0.0.1:8178"
	DefaultURL    = "http://127.0.0.1:8178"
)
