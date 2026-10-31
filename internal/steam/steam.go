// Package steam integra o host com o cliente Steam.
package steam

import "tether/internal/platform"

// bigPictureURL é o protocolo que o cliente Steam registra para abrir o modo
// Big Picture (interface de sofá, navegável por controle).
const bigPictureURL = "steam://open/bigpicture"

// LaunchBigPicture abre o Steam no modo Big Picture.
func LaunchBigPicture() error {
	return platform.OpenURL(bigPictureURL)
}
