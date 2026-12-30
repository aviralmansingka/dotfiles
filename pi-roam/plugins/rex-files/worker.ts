import { agentTool, defineFacet, obj, opt, str } from '@earendil-works/pi-roam/v1';
import { answered, type CodeModeTool, switchedTools, switchesTools } from '@earendil-works/pi-roam/v1/worker/harness';
import { names, Discovery, seed } from './contract.ts';

function tool(name: typeof names[number]): CodeModeTool {
  const path = opt(str({min: 1}));
  const description = {ls: 'List a directory.', grep: 'Search text by regular expression.', find: 'Find files by glob.'}[name];
  return {
    name: agentTool(Discovery.name, name), description,
    parameters: name === 'ls' ? obj({path}) : obj({path, pattern: str({min: 1})}),
    structuredOutputSchema: str(),
    async execute(args, {env}, context) {
      if (!env) throw Error('Select a session machine');
      const {path = '.', pattern} = args as {path?: string, pattern: string};
      if (path === '-' || path.startsWith('/') || path.split('/').includes('..')) throw Error('Use a project-relative path');
      const command = name === 'ls' ? ['ls', '-A', '--', path] : ['rg', '--no-config', '--color=never',
        ...(name === 'find' ? ['--files', '--glob', pattern] : ['--line-number', '--with-filename', '-e', pattern]), '--', path];
      let out = '', err = '';
      const result = await env.exec(command, {timeout: 20, onOutput(text, _, {stream}) {
        if (stream === 'stdout') out = (out + text).slice(0, 50001);
        else err = (err + text).slice(0, 2048);
      }}, context);
      if (!result.ok) throw result.error;
      if (result.value.exitCode !== 0 && !(result.value.exitCode === 1 && name !== 'ls')) throw Error(err || 'Discovery failed');
      return answered(out.length > 50000 ? out.slice(0, 50000) + '\n[truncated]' : out);
    },
  };
}
export default defineFacet((_, self) => {
  switchedTools(self, Discovery, names.map(tool));
  switchesTools(self, Discovery, { names, seed, description: 'List and search project files without a shell.' });
});
