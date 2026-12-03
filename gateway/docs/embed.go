// Package docs встраивает описание API в бинарь Gateway: GET /openapi.yaml и GET /docs.
package docs

import _ "embed"

//go:embed openapi.yaml
var OpenAPI []byte

// SwaggerUI загружает интерфейс Swagger UI с CDN и показывает /openapi.yaml.
//
//go:embed swagger.html
var SwaggerUI []byte
