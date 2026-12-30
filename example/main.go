// Demo of db-connector: go run ./example, then open http://127.0.0.1:8173
package main

import (
	"context"
	_ "embed"
	"html/template"
	"log"
	"net/http"

	dbconnector "github.com/SORNISITH/db-connector"
	themeui "github.com/SORNISITH/theme-ui"
	"github.com/gin-gonic/gin"
)

//go:embed index.html
var pageText string

var page = template.Must(template.New("page").Parse(pageText))

// check [Private]: stops the demo on a setup error.
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	ctx := context.Background()
	conn, err := dbconnector.Open(ctx, dbconnector.Config{
		Dialect: dbconnector.SQLite,
		DSN:     ":memory:",
	})
	check(err)
	defer conn.Close()

	_, err = conn.DB.ExecContext(ctx, `CREATE TABLE books (id TEXT PRIMARY KEY, title TEXT)`)
	check(err)
	_, err = conn.DB.ExecContext(ctx, `CREATE TABLE orders (id TEXT PRIMARY KEY, total_cents INTEGER)`)
	check(err)

	r := gin.New()
	check(themeui.New(themeui.Config{Router: r, Pick: func(c *gin.Context) themeui.Theme {
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		return theme
	}}).Init())
	r.GET("/", func(c *gin.Context) {
		if name, set := c.GetQuery("theme"); set {
			if theme, ok := themeui.Find(name); ok {
				c.SetCookie("theme", theme.Name, 0, "/", "", false, true)
			} else {
				c.SetCookie("theme", "", -1, "/", "", false, true)
			}
			c.Redirect(http.StatusSeeOther, "/")
			return
		}
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		c.Header("Content-Type", "text/html; charset=utf-8")
		if err := page.Execute(c.Writer, gin.H{"Themes": themeui.Themes, "Theme": theme}); err != nil {
			log.Print(err)
		}
	})
	r.GET("/api/db/status", gin.WrapH(conn.StatusHandler()))
	r.GET("/api/db/exists", func(c *gin.Context) {
		table := c.Query("table")
		exists, err := conn.TableExists(c.Request.Context(), table)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"table": table, "exists": exists})
	})
	r.POST("/api/db/tables", func(c *gin.Context) {
		var in struct {
			Name string `json:"name"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if ok, err := conn.TableExists(c.Request.Context(), in.Name); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		} else if !ok {
			if _, err := conn.DB.ExecContext(c.Request.Context(), `CREATE TABLE "`+in.Name+`" (id TEXT PRIMARY KEY)`); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
		}
		c.JSON(http.StatusOK, conn.Status(c.Request.Context()))
	})
	check(r.Run("127.0.0.1:8173"))
}
