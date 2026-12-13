import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import './index.css';
import App from './App';
import { AppPreferencesProvider } from './contexts/AppPreferencesContext';
import { ConfirmProvider } from './contexts/ConfirmContext';
import { installWindowsImeFocusFix } from './utils/windowsImeFix';

installWindowsImeFocusFix();

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <AppPreferencesProvider>
      <ConfirmProvider>
        <App />
      </ConfirmProvider>
    </AppPreferencesProvider>
  </StrictMode>,
);
