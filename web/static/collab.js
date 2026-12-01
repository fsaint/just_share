// Editing and commenting on a collaborative share. The server renders everything; this script
// only posts JSON and reloads the page.
(function () {
  'use strict';
  // Controls are found by data-c, never by id or class: the document's own HTML may carry ids
  // and classes (a heading "# author" gets id="author"), but the sanitizer drops data attributes.
  var $ = function (name) { return document.querySelector('[data-c="' + name + '"]'); };
  var all = function (name) { return document.querySelectorAll('[data-c="' + name + '"]'); };
  var root = $('collab');
  if (!root) return;
  var slug = root.dataset.slug, version = Number(root.dataset.version);
  var author = $('author'), cmsg = $('c-msg'), emsg = $('edit-msg');

  document.querySelectorAll('[data-js]').forEach(function (el) { el.hidden = false; });

  try { author.value = localStorage.getItem('js-name') || ''; } catch (e) { /* storage blocked */ }
  author.addEventListener('change', function () {
    try { localStorage.setItem('js-name', author.value.trim()); } catch (e) { /* storage blocked */ }
  });

  // name() returns the typed name, or asks for it and returns ''.
  function name(msgEl) {
    var n = author.value.trim();
    if (!n) {
      msgEl.textContent = 'Type your name first.';
      author.scrollIntoView({ block: 'center' });
      author.focus();
    }
    return n;
  }

  function post(path, body) {
    return fetch('/' + slug + path, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
    }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (j) { return { status: r.status, body: j }; });
    });
  }

  // send posts and reloads on success, landing on hash(result) when given; otherwise it shows
  // the server's message in msgEl.
  function send(path, body, msgEl, hash) {
    msgEl.textContent = '';
    post(path, body).then(function (r) {
      if (r.status >= 200 && r.status < 300) {
        if (hash) location.hash = hash(r.body);
        location.reload();
        return;
      }
      msgEl.textContent = r.status === 429 ? 'Too many changes at once. Wait a moment and try again.'
        : (r.body.error || 'That did not work (' + r.status + ').');
    }, function () { msgEl.textContent = 'Could not reach the server.'; });
  }

  // Editing
  var editBtn = $('edit'), editor = $('editor'), doc = $('doc'), src = $('src');
  if (editBtn) {
    editBtn.hidden = false;
    editBtn.addEventListener('click', function () {
      editor.hidden = false; doc.hidden = true; editBtn.hidden = true; src.focus();
    });
    $('cancel').addEventListener('click', function () {
      src.value = src.defaultValue; emsg.textContent = '';
      editor.hidden = true; doc.hidden = false; editBtn.hidden = false;
    });
    editor.addEventListener('submit', function (e) {
      e.preventDefault();
      var n = name(emsg);
      if (!n) return;
      emsg.textContent = 'Saving…';
      post('/edits', { base_version: version, author: n, body: src.value }).then(function (r) {
        if (r.status === 200 || r.status === 201) { location.href = root.dataset.final; return; }
        if (r.status === 409 && r.body.current_version) {
          emsg.textContent = 'Someone else saved a newer version while you were editing. Your text is still here: ';
          var a = document.createElement('a');
          a.href = root.dataset.final; a.target = '_blank'; a.rel = 'noopener';
          a.textContent = 'open the latest version in a new tab';
          emsg.appendChild(a);
          emsg.appendChild(document.createTextNode(', bring your changes over, and save there.'));
          return;
        }
        emsg.textContent = r.status === 429 ? 'Too many changes at once. Wait a moment and try again.'
          : (r.body.error || 'Saving failed (' + r.status + ').');
      }, function () { emsg.textContent = 'Could not reach the server. Your text is still here.'; });
    });
  }

  // New thread, on the whole document or on one paragraph
  var form = $('new-comment'), where = $('new-where'), clear = $('new-clear'), quote = '';
  function target(q) {
    quote = q;
    var s = q.replace(/\s+/g, ' ');
    where.textContent = q ? 'On: “' + (s.length > 90 ? s.slice(0, 90) + '…' : s) + '”' : 'On the whole document';
    clear.hidden = !q;
  }
  clear.addEventListener('click', function () { target(''); });
  all('addc').forEach(function (b) {
    b.addEventListener('click', function () {
      target(b.parentElement.dataset.quote || '');
      form.scrollIntoView({ block: 'center' });
      form.elements.body.focus();
    });
  });
  form.addEventListener('submit', function (e) {
    e.preventDefault();
    var n = name(cmsg), body = form.elements.body.value.trim();
    if (!n || !body) return;
    send('/comments', { author: n, body: body, quote: quote }, cmsg, function (c) { return '#t' + c.id; });
  });

  // Replies, resolve, reopen
  document.querySelectorAll('[data-thread]').forEach(function (t) {
    var id = Number(t.dataset.thread), hash = function () { return '#t' + id; };
    var reply = t.querySelector('[data-c="reply"]');
    if (reply) reply.addEventListener('submit', function (e) {
      e.preventDefault();
      var n = name(cmsg), body = reply.elements.body.value.trim();
      if (n && body) send('/comments', { author: n, body: body, parent_id: id }, cmsg, hash);
    });
    var res = t.querySelector('[data-c="resolve"]');
    if (res) res.addEventListener('click', function () {
      var n = name(cmsg);
      if (n) send('/comments/' + id + '/resolve', { author: n }, cmsg);
    });
    var re = t.querySelector('[data-c="reopen"]');
    if (re) re.addEventListener('click', function () {
      var n = name(cmsg);
      if (n) send('/comments/' + id + '/reopen', { author: n }, cmsg, hash);
    });
  });

  // Restore an earlier version (saved as a new one)
  all('restore').forEach(function (b) {
    b.addEventListener('click', function () {
      var n = name(cmsg);
      if (!n) return;
      post('/restore', { version: Number(b.dataset.version), author: n }).then(function (r) {
        if (r.status === 200 || r.status === 201) location.href = root.dataset.final;
        else cmsg.textContent = r.body.error || 'Restore failed (' + r.status + ').';
      });
    });
  });
})();
