import { render, screen } from '@testing-library/react';
import { describe, it, expect } from 'vitest';
import App from './App';
import { clearAuthSession } from './lib/api';

describe('PulseOps App', () => {
  it('renders authentication screen when unauthenticated', async () => {
    clearAuthSession();
    render(<App />);
    expect(await screen.findByText('PulseOps')).toBeInTheDocument();
    expect(screen.getByText('Observe. Detect. Respond.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /sign in to pulseops/i })).toBeInTheDocument();
  });
});
