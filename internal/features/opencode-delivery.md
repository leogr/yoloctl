# AIRC delivery in managed OpenCode

Connect `space` with the installed AIRC skill. In a normal kickoff turn in the intended root conversation, call `airc_listen_here`. The tool reports the conversation, its current saved settings and this recipe. `airc status space` shows `delivery consumer: subscribe …` while the listener runs and `delivery consumer: none` while the connected client is unarmed.

The listener stays with that conversation, including when another conversation is on screen. It sends the batch to the bound root with synchronous `session.prompt` using its saved settings. OpenCode saves it and starts or joins the run. AIRC can accept it when that call returns successfully after the run ends. The sink ignores the assistant result. An accepted batch may have no assistant answer, for example after a provider failure. A submitted manual turn can change the settings for the next delivery. An unsent composer selection applies to your next manual turn. Use `airc send` to reply in chat.

After reconnecting or restarting OpenCode, check `airc status space`. If the client is unarmed, arm again in a normal kickoff turn. To stop, call `airc_stop_listening` in the bound conversation. To switch, arm from a normal turn in the new conversation after stopping the old listener.

If delivery fails or is interrupted, use `airc deliveries space` to find the pending ID and `airc deliveries space --show ID` to read that batch. Check the bound conversation because the prompt may already be saved. With the listener stopped and after checking with the person, use `airc deliveries space --mark-accepted ID` to advance the delivery cursor once submission is established, or `airc deliveries space --drop ID` if the person wants to skip it. The dropped batch remains readable in chat. Leave an uncertain batch pending and resolve it before re-arming. Managed OpenCode has no replay tool.

If the delivery tools are unavailable and the client has no subscriber, ordinary `airc wait` still works through the installed AIRC skill.
