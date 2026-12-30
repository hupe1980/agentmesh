// Search the Zola index locally.
(() => {
  const button = document.querySelector('.search');
  const dialog = document.querySelector('#doc-search');
  const field = dialog.querySelector('input');
  const results = dialog.querySelector('ul');
  const status = dialog.querySelector('[role=status]');
  let pages;
  let loading = false;

  function showMatches() {
    if (!pages) return;
    const terms = field.value.toLowerCase().trim().split(/\s+/).filter(Boolean);
    const matches = [];
    for (const page of pages) {
      let score = 0;
      for (const term of terms) {
        if (page.title.toLowerCase().includes(term)) score += 12;
        else if (page.description?.toLowerCase().includes(term)) score += 5;
        else if (page.text.includes(term)) score += 1;
        else { score = -1; break; }
      }
      if (score >= 0) matches.push({ page, score });
    }
    matches.sort((a, b) => b.score - a.score);
    status.textContent = matches.length ? matches.length + (matches.length === 1 ? ' matching guide' : ' matching guides') : 'No matches. Try a node name or a package.';
    results.replaceChildren();
    for (const { page } of matches) {
      const row = document.createElement('li');
      const link = document.createElement('a');
      link.href = page.url;
      link.textContent = page.title;
      const summary = document.createElement('small');
      summary.textContent = page.description;
      link.append(summary);
      row.append(link);
      results.append(row);
    }
    results.scrollTop = 0;
  }

  async function openSearch() {
    if (!dialog.open) dialog.showModal();
    field.select();
    if (pages || loading) return;
    loading = true;
    status.textContent = 'Loading guides…';
    try {
      const response = await fetch(dialog.dataset.index);
      if (!response.ok) throw new Error('Search index unavailable');
      const index = await response.json();
      pages = index.map(page => ({ ...page, text: page.body.toLowerCase() }));
      showMatches();
    } catch {
      status.textContent = 'Search is unavailable. Use the documentation links or reopen to retry.';
    } finally {
      loading = false;
    }
  }

  field.addEventListener('input', showMatches);
  button.addEventListener('click', openSearch);
  document.addEventListener('keydown', event => {
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
      event.preventDefault();
      openSearch();
    }
  });
  dialog.addEventListener('keydown', event => {
    if (event.key === 'Enter' && event.target === field) {
      event.preventDefault();
      results.querySelector('a')?.click();
    }
    if (!['ArrowDown', 'ArrowUp'].includes(event.key)) return;
    const links = Array.from(results.querySelectorAll('a'));
    const next = links.indexOf(document.activeElement) + (event.key === 'ArrowDown' ? 1 : -1);
    event.preventDefault();
    (links[next] || field).focus();
  });
})();

const demo = document.querySelector('.demo');
if (demo) {
  const outcomes = {
    approve: ['Step 04 / 04', 'Order shipped'],
    reject: ['Stopped at step 03', 'Shipping blocked'],
    review: ['Step 03 / 04', 'Awaiting approval'],
  };
  demo.querySelectorAll('button').forEach(button => button.addEventListener('click', () => {
    const state = button.dataset.action === 'reset' ? 'review' : button.dataset.action;
    demo.dataset.state = state;
    demo.querySelector('small').textContent = outcomes[state][0];
    demo.querySelector('strong').textContent = outcomes[state][1];
    demo.querySelectorAll('button').forEach(control => {
      control.hidden = (control.dataset.action === 'reset') === (state === 'review');
    });
    demo.querySelector('button:not([hidden])').focus({ preventScroll: true });
  }));
}

const guides = document.querySelector('.book details');
if (guides) {
  const compact = window.matchMedia('(max-width: 920px)');
  const updateMenu = () => { guides.open = !compact.matches; };
  updateMenu();
  compact.addEventListener('change', updateMenu);
  const current = guides.querySelector('[aria-current]');
  if (current && !compact.matches) guides.parentNode.scrollTop = Math.max(0, current.offsetTop - 170);
}

document.querySelectorAll('.prose pre').forEach(pre => {
  const wrapper = document.createElement('div');
  wrapper.className = 'codeblock';
  wrapper.dataset.language = pre.querySelector('code').dataset.lang || 'output';
  pre.before(wrapper);
  const copy = document.createElement('button');
  copy.className = 'copy';
  copy.textContent = 'Copy';
  wrapper.append(pre, copy);
});

document.querySelectorAll('.copy').forEach(button => {
  const code = button.dataset.copy ? document.getElementById(button.dataset.copy) : button.parentNode.querySelector('code');
  const label = button.textContent;
  button.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(code.textContent.trimEnd());
      button.textContent = 'Copied';
    } catch {
      window.getSelection().selectAllChildren(code);
      button.textContent = 'Selected';
    }
    setTimeout(() => { button.textContent = label; }, 1800);
  });
});
