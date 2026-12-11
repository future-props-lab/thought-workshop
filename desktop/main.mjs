import {runDesktop} from '@fpl/desktop-runtime';
import {fileURLToPath} from 'node:url';
await runDesktop({root:fileURLToPath(new URL('../',import.meta.url)),applicationId:'dsh-thought-workshop',title:'思绪工坊'});
