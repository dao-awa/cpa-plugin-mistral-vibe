package main

import (
	"context"
	"encoding/json"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi/v2"
)

type request struct {
	call *wire.Call
	raw  []byte
}

func (r request) Decode(destination any) error {
	if r.call != nil {
		return r.call.Borrow(destination)
	}
	return json.Unmarshal(r.raw, destination)
}

func (r request) Context() context.Context {
	return context.Background()
}
