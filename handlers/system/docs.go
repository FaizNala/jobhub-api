package system

import (
	"net/http"

	httpSwagger "github.com/swaggo/http-swagger/v2"
	"github.com/swaggo/swag"
	"go.laravel.com/web"

	_ "app/docs"
	"app/services"
)

var swaggerUI = web.WrapHandler(httpSwagger.Handler(
	httpSwagger.URL("/docs/openapi.json"),
))

func DocsRedirect(r *web.Request) *web.Response {
	if !services.From(r).SwaggerEnabled {
		return web.Abort(http.StatusNotFound)
	}

	return web.Redirect("/docs/index.html")
}

func DocsSpec(r *web.Request) *web.Response {
	if !services.From(r).SwaggerEnabled {
		return web.Abort(http.StatusNotFound)
	}

	doc, err := swag.ReadDoc()
	if err != nil {
		return web.Fail(err)
	}

	res := web.Text(doc)
	res.Header.Set("Content-Type", "application/json; charset=utf-8")

	return res
}

func DocsUI(r *web.Request) *web.Response {
	if !services.From(r).SwaggerEnabled {
		return web.Abort(http.StatusNotFound)
	}
	if r.RequestURI == "" {
		r.RequestURI = r.URL.RequestURI()
	}

	return swaggerUI(r)
}
