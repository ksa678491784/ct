package ct

import (
	"encoding/json"

	"gopkg.in/yaml.v3"
)

func jsonOutput(result []chains) ([]byte, error) {
	layerProxyLines := [][][]string{}
	for layer := range result {
		layerProxyLines = append(layerProxyLines, result[layer].proxyLines())
	}
	return json.Marshal(layerProxyLines)
}

func mihomoOutput(cfg *config, result []chains, complete bool) ([]byte, error) {
	output := struct {
		Proxies []map[string]any
		Groups  []map[string]any
	}{}

	for layer := range result {
		outProxies, outGroup := result[layer].mihomoConfig(&cfg.Layers[layer])
		output.Proxies = append(output.Proxies, outProxies...)
		output.Groups = append(output.Groups, outGroup)
	}

	outputMap := map[string]any{
		"proxies":      output.Proxies,
		"proxy-groups": output.Groups,
	}

	if complete {
		outputMap = mergeSkeleton(outputMap, cfg.MihomoOutput)
	}

	return yaml.Marshal(outputMap)
}

func mergeSkeleton(outputMap, skel map[string]any) map[string]any {
	for key, output := range outputMap {
		if sk, ok := skel[key].([]any); ok {
			if out, ok := output.([]map[string]any); ok {
				skel[key] = append(unpackArray(out), sk...)
			}
		} else {
			skel[key] = output
		}
	}
	return skel
}
