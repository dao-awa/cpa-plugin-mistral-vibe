//go:build cgo

package main

import "C"

import (
	"unsafe"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	wire "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi/v2"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi/v2/native"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi/v2/pb"
)

//export cliproxy_plugin_init_v2
func cliproxy_plugin_init_v2(host, plugin unsafe.Pointer) C.int {
	return C.int(native.Init(host, plugin, binaryHandler, nil))
}

func binaryHandler(call *wire.Call) (*wire.Result, error) {
	method := call.Method()
	if method == pluginabi.MethodPluginQuiesce {
		return nil, nil
	}
	data, err := dispatch(method, request{call: call})
	if err != nil {
		return nil, err
	}
	result := &wire.Result{Data: data}
	if method == pluginabi.MethodExecutorExecuteStream {
		result.Mode = pb.StreamMode_INLINE
	}
	return result, nil
}
