package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ape-agent/internal/llm"
)

//
type ToolOutput struct {
	Content []llm.ContentBlock
	isError bool
}

type Tool 