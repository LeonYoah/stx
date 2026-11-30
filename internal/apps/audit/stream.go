/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package audit

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"strings"
)

func StreamRedactedText(w io.Writer, r io.Reader, maxBytes int64) (int64, error) {
	if maxBytes > 0 {
		r = io.LimitReader(r, maxBytes)
	}
	br := bufio.NewReaderSize(r, 64*1024)
	flusher, _ := w.(http.Flusher)
	var written int64
	var sinceFlush int64
	const maxChunkBeforeFlush = 64 * 1024
	const maxLineBytes = 256 * 1024
	var lineBuf strings.Builder
	flushChunk := func(raw string) error {
		if raw == "" {
			return nil
		}
		redacted := RedactText(raw)
		n, err := io.WriteString(w, redacted)
		written += int64(n)
		sinceFlush += int64(n)
		if err != nil {
			return err
		}
		if flusher != nil && sinceFlush >= maxChunkBeforeFlush {
			flusher.Flush()
			sinceFlush = 0
		}
		return nil
	}
	for {
		frag, err := br.ReadSlice('\n')
		if len(frag) > 0 {
			lineBuf.Write(frag)
		}
		if err == bufio.ErrBufferFull {
			if lineBuf.Len() >= maxLineBytes {
				if wErr := flushChunk(lineBuf.String()); wErr != nil {
					return written, wErr
				}
				lineBuf.Reset()
			}
			continue
		}
		if lineBuf.Len() > 0 {
			if wErr := flushChunk(lineBuf.String()); wErr != nil {
				return written, wErr
			}
			lineBuf.Reset()
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return written, err
		}
	}
	if flusher != nil && sinceFlush > 0 {
		flusher.Flush()
	}
	return written, nil
}
