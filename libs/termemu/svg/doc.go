// Package svg draws a termemu screen as an SVG image, and a driver recording as an
// animated replay of its frames. The images are the reviewed goldens of ptytest's
// --svg flag, and the replay is for a person to watch.
//
// The package reads cells, styles, the cursor and the recording's events. It does
// not import the tape or testing, so the renderers work from any caller that holds a
// snapshot or a recording, and they never change the screen they draw.
package svg
