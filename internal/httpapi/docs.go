package httpapi

import "github.com/gin-gonic/gin"

const swaggerUIPage = `<!DOCTYPE html>
<html>
<head>
  <title>SMS API docs</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css" />
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.onload = () => {
      window.ui = SwaggerUIBundle({
        url: '/openapi.yaml',
        dom_id: '#swagger-ui',
      });
    };
  </script>
</body>
</html>`

func docsHandler(c *gin.Context) {
	c.Data(200, "text/html; charset=utf-8", []byte(swaggerUIPage))
}
