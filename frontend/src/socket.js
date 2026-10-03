import { io } from 'socket.io-client'

export function initSocket() {
	let siteName = window.site_name || window.location.hostname
	let url = `${window.location.origin}/${siteName}`

	let socket = io(url, {
		path: '/socket.io',
		withCredentials: true,
		reconnectionAttempts: 5,
	})
	return socket
}
