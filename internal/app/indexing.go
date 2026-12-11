package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/search"
)

// ChunkStreamer streams chunks for indexing.
type ChunkStreamer interface {
	StreamChunks(ctx context.Context, ch chan<- domain.Chunk) error
}

// IndexChunks coordinates the streaming and indexing of chunks.
func IndexChunks(ctx context.Context, streamer ChunkStreamer, indexer search.Searcher) error {
	return streamChunksInto(ctx, streamer, indexer.Index)
}

// streamChunksInto streams chunks from streamer into consume, which reads
// them until the stream closes, and reports the first meaningful failure of
// the two.
func streamChunksInto(ctx context.Context, streamer ChunkStreamer, consume func(context.Context, <-chan domain.Chunk) error) error {
	indexCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	chunksChan := make(chan domain.Chunk, 100)
	producerErrs := make(chan error, 1)

	go func() {
		defer close(chunksChan)
		producerErrs <- streamer.StreamChunks(indexCtx, chunksChan)
	}()

	indexErr := consume(indexCtx, chunksChan)

	var producerErr error
	select {
	case producerErr = <-producerErrs:
	default:
		cancel()
		producerErr = <-producerErrs
	}

	producerCanceled := errors.Is(producerErr, context.Canceled) || errors.Is(producerErr, context.DeadlineExceeded)
	if producerErr != nil && (!producerCanceled || indexErr == nil) {
		return fmt.Errorf("stream chunks: %w", producerErr)
	}
	if indexErr != nil {
		return fmt.Errorf("index chunks: %w", indexErr)
	}
	return nil
}
