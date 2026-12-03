# Setup for a UI review

The deslop macro coordinates six skills. For a new project, run these commands from its root. Choose the same agent and installation scope you used for deslop. Existing project copies or an installed Impeccable plugin also work.

```sh
npx skills add heydamir/unslop --skill unslop
npx skills add Leonxlnx/taste-skill --skill design-taste-frontend
npx skills add Leonxlnx/taste-skill-classics --skill gpt-taste
npx skills add vercel-labs/agent-skills --skill vercel-react-best-practices vercel-composition-patterns
npx skills add pbakaus/impeccable --skill impeccable
```

Use a host with a browser for screenshots and interaction tests, and ImageGen for the two creative directions. The local prompt and gallery helpers use Node.js and its standard library. They write review artifacts in the target project. Record any missing review lens or host capability as a coverage gap.

If your agent already has another skill named `deslop`, use a project-scoped install in the project where you want the UI macro. Check that invoking it opens **Deslop UI review**.
