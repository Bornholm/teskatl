// navigator.clipboard needs HTTPS; execCommand also works on plain HTTP.
document.querySelectorAll('.cmd button').forEach(function (button) {
  var code = button.previousElementSibling;
  button.hidden = false;
  button.addEventListener('click', function () {
    getSelection().selectAllChildren(code);
    var ok = document.execCommand('copy');
    button.textContent = ok ? 'Copied' : 'Press Ctrl+C';
    setTimeout(function () { button.textContent = 'Copy'; }, 2000);
  });
});
