- 新增連接埠轉送：把只有遠端能連上的位址（PLC、閘道、攝影機的網頁）轉送到自己的電腦，TCP 與 UDP 皆可，經 Tailscale、Tailcat 與直連都能使用；被控端命令列為 rsagent ctl forward-add
- 修正安裝系統服務後，視窗一直停在「正在重新啟動」
- 安裝程式依所選語言顯示，選項與設定頁一致；開啟視窗時不再閃白
- 使用內建節點時，斷線的裝置約一分鐘內讓出序列埠

- Port forwarding: reach addresses only the remote computer can reach (a PLC, a gateway, a camera page) from your own computer, over TCP or UDP and through Tailscale, Tailcat or a direct connection; on the command line of the remote computer, use rsagent ctl forward-add
- Fixed the window staying at “rsagent is restarting” after installing the system service
- The installer follows the selected language and offers the same options as the settings page; the window no longer opens blank
- With the built-in node, a device that loses its connection frees the serial port within about a minute
