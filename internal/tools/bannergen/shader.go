package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var sceneShader = regexp.MustCompile("(?s)const FS_SCENE = (`.*?`);")

type patch struct{ from, to string }

var patches = []patch{
	{
		"uniform float uDark;",
		"uniform float uDark;\n  uniform float uMask;\n  uniform vec2 uCenter;",
	},
	{
		"vec2 center = uCompact > 0.5 ? vec2(0.56, 0.52) : vec2(0.73, 0.54);",
		"vec2 center = uCenter;",
	},
	{"vec3 rd = normalize(vec3(p.x, p.y - 0.02, -2.65));", "vec3 rd = normalize(vec3(p.x, p.y - 0.02, -3.0));"},
	{"if (st > 0.974 && y > m1 + 0.08) {", "if (st > 2.0 && y > m1 + 0.08) {"},
	{
		"col = pow(clamp(col, 0.0, 1.0), vec3(0.90));\n    fragColor = vec4(col, 1.0);",
		"if (uMask > 0.5) {\n      float hit = (tHit < tWater && hitMat > 0.0) ? 1.0 : 0.0;\n      fragColor = vec4(vec3(hit), 1.0);\n      return;\n    }\n" +
			"    col = pow(clamp(col, 0.0, 1.0), vec3(0.90));\n    float lum = dot(col, vec3(0.299, 0.587, 0.114));\n    fragColor = vec4(vec3(lum), 1.0);",
	},
}

func loadShader(path string) (string, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	match := sceneShader.FindSubmatch(source)
	if match == nil {
		return "", fmt.Errorf("%s: FS_SCENE not found", path)
	}
	shader := string(match[1])
	for _, p := range patches {
		if strings.Count(shader, p.from) != 1 {
			return "", fmt.Errorf("%s: patch target not found exactly once: %q", path, p.from)
		}
		shader = strings.Replace(shader, p.from, p.to, 1)
	}

	return shader, nil
}
