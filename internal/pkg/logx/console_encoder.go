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
package logx

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.uber.org/zap/buffer"
	"go.uber.org/zap/zapcore"
)

var bufPool = buffer.NewPool()

type LocationProvider func() *time.Location

func NewJSONEncoder(locFn LocationProvider) zapcore.Encoder {
	cfg := zapcore.EncoderConfig{
		TimeKey:       "time",
		LevelKey:      "level",
		NameKey:       "module",
		CallerKey:     "caller",
		MessageKey:    "msg",
		StacktraceKey: "stacktrace",
		LineEnding:    zapcore.DefaultLineEnding,
		EncodeLevel:   zapcore.LowercaseLevelEncoder,
		EncodeTime: func(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
			enc.AppendString(inLocation(t, locFn).Format("2006-01-02T15:04:05.000Z07:00"))
		},
		EncodeDuration: zapcore.StringDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}
	return zapcore.NewJSONEncoder(cfg)
}

func NewConsoleEncoder(colorize bool, locFn LocationProvider) zapcore.Encoder {
	return &kvConsoleEncoder{
		colorize: colorize,
		locFn:    locFn,
	}
}

type kvPair struct {
	key string
	val string
}

type kvConsoleEncoder struct {
	colorize   bool
	locFn      LocationProvider
	namespaces []string
	pairs      []kvPair
}

func (e *kvConsoleEncoder) Clone() zapcore.Encoder {
	cloned := &kvConsoleEncoder{
		colorize: e.colorize,
		locFn:    e.locFn,
	}
	if len(e.namespaces) > 0 {
		cloned.namespaces = make([]string, len(e.namespaces))
		copy(cloned.namespaces, e.namespaces)
	}
	if len(e.pairs) > 0 {
		cloned.pairs = make([]kvPair, len(e.pairs))
		copy(cloned.pairs, e.pairs)
	}
	return cloned
}

func (e *kvConsoleEncoder) EncodeEntry(ent zapcore.Entry, fields []zapcore.Field) (*buffer.Buffer, error) {
	enc := e.Clone().(*kvConsoleEncoder)
	for i := range fields {
		fields[i].AddTo(enc)
	}

	line := bufPool.Get()
	line.AppendString(inLocation(ent.Time, e.locFn).Format("2006-01-02 15:04:05.000"))
	line.AppendByte(' ')
	line.AppendString(formatLevel(ent.Level, e.colorize))

	if ent.LoggerName != "" {
		line.AppendString(" [")
		line.AppendString(ent.LoggerName)
		line.AppendByte(']')
	}

	if ent.Caller.Defined {
		line.AppendByte(' ')
		line.AppendString(ent.Caller.TrimmedPath())
	}

	msg := sanitizeMessage(ent.Message)
	if msg != "" {
		line.AppendString("  ")
		line.AppendString(msg)
	}

	if len(enc.pairs) > 0 {
		line.AppendString("  ")
		for i, p := range enc.pairs {
			if i > 0 {
				line.AppendByte(' ')
			}
			line.AppendString(p.key)
			line.AppendByte('=')
			line.AppendString(p.val)
		}
	}

	line.AppendString(zapcore.DefaultLineEnding)
	if ent.Stack != "" {
		line.AppendString(ent.Stack)
		if !strings.HasSuffix(ent.Stack, "\n") {
			line.AppendString(zapcore.DefaultLineEnding)
		}
	}
	return line, nil
}

func (e *kvConsoleEncoder) prefixKey(key string) string {
	if len(e.namespaces) == 0 {
		return key
	}
	return strings.Join(e.namespaces, ".") + "." + key
}

func (e *kvConsoleEncoder) appendKV(key, rawVal string) {
	if key == "" {
		return
	}
	e.pairs = append(e.pairs, kvPair{
		key: e.prefixKey(key),
		val: rawVal,
	})
}

func (e *kvConsoleEncoder) OpenNamespace(key string) {
	if key != "" {
		e.namespaces = append(e.namespaces, key)
	}
}

func (e *kvConsoleEncoder) AddArray(key string, marshaler zapcore.ArrayMarshaler) error {
	m := zapcore.NewMapObjectEncoder()
	if err := m.AddArray(key, marshaler); err != nil {
		return err
	}
	return e.addMarshaledValue(key, m.Fields[key])
}

func (e *kvConsoleEncoder) AddObject(key string, marshaler zapcore.ObjectMarshaler) error {
	m := zapcore.NewMapObjectEncoder()
	if err := m.AddObject(key, marshaler); err != nil {
		return err
	}
	return e.addMarshaledValue(key, m.Fields[key])
}

func (e *kvConsoleEncoder) AddReflected(key string, value interface{}) error {
	return e.addMarshaledValue(key, value)
}

func (e *kvConsoleEncoder) addMarshaledValue(key string, value interface{}) error {
	raw, err := json.Marshal(value)
	if err != nil {
		e.appendKV(key, formatStringValue(fmt.Sprintf("%+v", value)))
		return nil
	}
	e.appendKV(key, string(raw))
	return nil
}

func (e *kvConsoleEncoder) AddBinary(key string, value []byte) {
	e.appendKV(key, base64.StdEncoding.EncodeToString(value))
}

func (e *kvConsoleEncoder) AddByteString(key string, value []byte) {
	e.AddString(key, string(value))
}

func (e *kvConsoleEncoder) AddBool(key string, value bool) {
	e.appendKV(key, strconv.FormatBool(value))
}

func (e *kvConsoleEncoder) AddComplex128(key string, value complex128) {
	e.appendKV(key, strconv.FormatComplex(value, 'g', -1, 128))
}

func (e *kvConsoleEncoder) AddComplex64(key string, value complex64) {
	e.appendKV(key, strconv.FormatComplex(complex128(value), 'g', -1, 64))
}

func (e *kvConsoleEncoder) AddDuration(key string, value time.Duration) {
	e.appendKV(key, FormatDuration(value))
}

func (e *kvConsoleEncoder) AddFloat64(key string, value float64) {
	switch {
	case math.IsNaN(value):
		e.appendKV(key, "NaN")
	case math.IsInf(value, 1):
		e.appendKV(key, "+Inf")
	case math.IsInf(value, -1):
		e.appendKV(key, "-Inf")
	default:
		e.appendKV(key, strconv.FormatFloat(value, 'f', -1, 64))
	}
}

func (e *kvConsoleEncoder) AddFloat32(key string, value float32) {
	e.AddFloat64(key, float64(value))
}

func (e *kvConsoleEncoder) AddInt(key string, value int) {
	e.AddInt64(key, int64(value))
}

func (e *kvConsoleEncoder) AddInt64(key string, value int64) {
	e.appendKV(key, strconv.FormatInt(value, 10))
}

func (e *kvConsoleEncoder) AddInt32(key string, value int32) {
	e.AddInt64(key, int64(value))
}

func (e *kvConsoleEncoder) AddInt16(key string, value int16) {
	e.AddInt64(key, int64(value))
}

func (e *kvConsoleEncoder) AddInt8(key string, value int8) {
	e.AddInt64(key, int64(value))
}

func (e *kvConsoleEncoder) AddString(key, value string) {
	e.appendKV(key, formatStringValue(value))
}

func (e *kvConsoleEncoder) AddTime(key string, value time.Time) {
	e.appendKV(key, inLocation(value, e.locFn).Format(time.RFC3339))
}

func (e *kvConsoleEncoder) AddUint(key string, value uint) {
	e.AddUint64(key, uint64(value))
}

func (e *kvConsoleEncoder) AddUint64(key string, value uint64) {
	e.appendKV(key, strconv.FormatUint(value, 10))
}

func (e *kvConsoleEncoder) AddUint32(key string, value uint32) {
	e.AddUint64(key, uint64(value))
}

func (e *kvConsoleEncoder) AddUint16(key string, value uint16) {
	e.AddUint64(key, uint64(value))
}

func (e *kvConsoleEncoder) AddUint8(key string, value uint8) {
	e.AddUint64(key, uint64(value))
}

func (e *kvConsoleEncoder) AddUintptr(key string, value uintptr) {
	e.AddUint64(key, uint64(value))
}

func FormatDuration(d time.Duration) string {
	neg := d < 0
	abs := d
	if neg {
		abs = -abs
	}
	var out string
	switch {
	case abs == 0:
		out = "0ms"
	case abs < time.Millisecond:
		out = fmt.Sprintf("%dµs", abs.Microseconds())
	case abs < time.Second:
		ms := float64(abs) / float64(time.Millisecond)
		if math.Mod(ms, 1) < 0.05 {
			out = fmt.Sprintf("%dms", int64(math.Round(ms)))
		} else {
			out = fmt.Sprintf("%.1fms", ms)
		}
	case abs < time.Minute:
		out = fmt.Sprintf("%.2fs", abs.Seconds())
	default:
		out = abs.Round(10 * time.Millisecond).String()
	}
	if neg {
		return "-" + out
	}
	return out
}

func formatStringValue(s string) string {
	if s == "" {
		return `""`
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '"' {
			return strconv.Quote(s)
		}
	}
	return s
}

func sanitizeMessage(msg string) string {
	trimmed := strings.TrimSpace(msg)
	if !strings.ContainsAny(trimmed, "\r\n") {
		return trimmed
	}
	normalized := strings.ReplaceAll(trimmed, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	parts := strings.Split(normalized, "\n")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			cleaned = append(cleaned, s)
		}
	}
	return strings.Join(cleaned, " | ")
}

func formatLevel(l zapcore.Level, colorize bool) string {
	var label, color string
	switch l {
	case zapcore.DebugLevel:
		label, color = "DEBUG", "\x1b[36m"
	case zapcore.InfoLevel:
		label, color = "INFO ", "\x1b[32m"
	case zapcore.WarnLevel:
		label, color = "WARN ", "\x1b[33m"
	case zapcore.ErrorLevel:
		label, color = "ERROR", "\x1b[31m"
	case zapcore.DPanicLevel, zapcore.PanicLevel:
		label, color = "PANIC", "\x1b[35m"
	case zapcore.FatalLevel:
		label, color = "FATAL", "\x1b[31m"
	default:
		label, color = l.CapitalString(), ""
	}
	if !colorize || color == "" {
		return label
	}
	return color + label + "\x1b[0m"
}

func inLocation(t time.Time, locFn LocationProvider) time.Time {
	if locFn != nil {
		if loc := locFn(); loc != nil {
			return t.In(loc)
		}
	}
	return t
}
