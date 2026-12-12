type Theme = 'light' | 'dark';

class ThemeState {
  current = $state<Theme>((document.documentElement.dataset.theme as Theme) || 'light');

  toggle() {
    this.set(this.current === 'dark' ? 'light' : 'dark');
  }

  set(t: Theme) {
    this.current = t;
    document.documentElement.dataset.theme = t;
    try {
      localStorage.setItem('sshcab-theme', t);
    } catch {
      /* storage disabled */
    }
  }
}

export const theme = new ThemeState();
