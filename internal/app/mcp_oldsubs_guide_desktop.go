//go:build !server

package app

// clearOldSubsGuide is the whole procedure for clearing old subs, for any
// agent. It is both a prompt (the user starts it) and what clear_old_subs_guide
// returns (an agent asked in plain words can't open prompts).
const clearOldSubsGuide = `Help me clear old subs (light frames) from my Eirin library: replace each target's old subs with one good stack, and delete the subs only after I confirm. Work in batches and stop after each one.

What I expect of a stack: a plain frame full of data, with no empty corners, of good subs only, saved in the folder a project of that target would have.

1. Prepare. Ask me up to which night subs count as old, if I haven't said so. Call get_overview: the library must be reachable and nothing running. Suggest a backup (Settings, Application, Back up now).
2. Choose. find_old_subs, then show me a table (target, subs, GB, nights, finished pictures) and agree on the targets and their order. The first batch is a pilot of 2 to 4 different ones.
   - unreadableSubs are damaged: they aren't stacked. Offer to reject them.
   - laterSubs means the target is still being shot: ask before stacking only its old part.
   - mosaic subs point at different places. That works, but a large grid of panels is better left alone, or stacked panel by panel (create_old_subs_projects takes a panel), whichever I choose.
3. Create. create_old_subs_projects with the keys and their frame counts. If a count differs from what we agreed on, stop and find out why. A target shot both in EQ and in alt-az mode becomes two projects, one per mode, because their frames are turned differently.
4. Reject bad subs. Eirin checks the new projects' subs by itself: call get_project until frameCheck.pending is 0 (if it stops going down, tell me: the check needs Siril). Then, for frameCheck.suspects, set_rejected and remove_frames_from_project. Do this once per project: removing frames moves the average, so a few new borderline ones may show up, and those stay. If over 15% of a project is suspect, ask me first. Rejecting only hides a sub; its file stays.
5. Stack. stack_projects with the project ids and no saveTo: each stack goes to the target's own folder, such as "M 48 S50". Follow it with get_stacking_status (waitSeconds 50).
6. Check. check_stacked_subs changes nothing and says, per project, whether its subs may go. Look at every stack with view_picture: round stars, no doubled stars or trails, no empty or noisy corners, the target well inside the picture. If a stack isn't good, say so and leave its subs alone.
7. Report and stop. Per project: subs, how many are in the stack, what was rejected or left out and why, areaPercent (the edges outside the stack are lost with the subs), GB, warnings, your verdict on the picture, and where the stack is. Never lower minStackedPercent on your own: a refused target keeps its subs unless I decide otherwise after seeing its stack.
8. Delete, only the projects I confirm after that report. A general "looks good" isn't a confirmation: ask, naming the projects and their counts. Do a dry run of delete_stacked_subs, compare it with what I confirmed, then repeat it with dryRun false and that expectedCount. If a count differs, stop. This can't be undone. It needs the "delete" access level (Settings, Agents), which I give and take back. If the tool doesn't show up after I changed it, ask me to reconnect the Eirin server in the agent.
9. Finish. Report what was deleted and the GB freed, offer to delete the projects (delete_project; the stacks are in the library), and remind me to lower the access level. Wait for me before the next batch.`
