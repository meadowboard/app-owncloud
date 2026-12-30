// Hands the session to the picker that opened this window, and closes it.
// Only a page of the app itself can receive the message. When the browser
// cut the link between the two windows on the way, nothing arrives and the
// page stays: the person closes it and presses the button once more, which
// then takes one step.
const token = document.body.dataset.token;
if (window.opener && token) {
  window.opener.postMessage({ type: 'owncloud-connected', token }, window.location.origin);
  window.close();
}
