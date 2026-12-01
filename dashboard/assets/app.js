import { readContext } from 'shared/context.js';
import { localizeTimes } from 'shared/time.js';
import { initSetup } from 'features/setup/index.js';
import { initPackages } from 'features/packages/index.js';

const context = readContext();
localizeTimes();

if (document.querySelector('#packages')) initPackages(context);

initSetup();
