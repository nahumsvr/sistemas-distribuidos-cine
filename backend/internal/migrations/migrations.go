// Paquete migrations embebe las migraciones SQL para que el binario las aplique
// con goose al arrancar, sin incluir archivos .sql en la imagen.
package migrations

import "embed"

//go:embed [0-9]*_*.sql
var FS embed.FS
