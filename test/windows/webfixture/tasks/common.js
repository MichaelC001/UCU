// What a page was sent goes to webfixture's log, so a test reads what really arrived.
function sent(form, message) {
  const values = {};
  for (const [k, v] of new FormData(form)) values[k] = values[k] ? values[k] + ',' + v : v;
  if (values.password) values.password = values.password.length + ' characters';
  fetch('/log', {method: 'POST', body: JSON.stringify({type: 'submit', page: location.pathname, values})});
  form.hidden = true;
  const p = document.createElement('p');
  p.id = 'done';
  p.textContent = message;
  form.after(p);
}
