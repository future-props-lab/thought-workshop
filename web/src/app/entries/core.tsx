import {createRoot} from 'react-dom/client';
import {CoreWorkspace, configureCorePlatform} from '@fpl/core-ui';
import '@fpl/core-ui/style.css';
configureCorePlatform({apiPrefix: '/v1/core', routePrefix: '/core', csrfCookie: 'dsh_thought_workshop_csrf', brandAsset: '/app-icon.svg', product: {name: '思绪工坊', projectsUrl: '/apps/thought-workshop'}});
createRoot(document.getElementById('root')!).render(<CoreWorkspace />);
