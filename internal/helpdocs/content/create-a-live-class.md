# Create a live class

Live classes are scheduled video sessions for a batch. Lumina creates the meeting for you on Zoom or Google Meet, so you need a conferencing account set up first.

## Step 1: Add a conferencing account

You need Moderator access to Settings. Click your name at the bottom of the sidebar, choose **Settings** and open the **Integrations** section.

### Zoom

1. Create a Server-to-Server OAuth app in the Zoom App Marketplace and copy its credentials.
2. In Lumina, open **Integrations → Zoom** and click **New**.
3. Fill in **Account Name**, **Account ID**, **Client ID** and **Client Secret**.
4. In **Member**, choose the evaluator whose meetings these credentials will host.
5. Click **Save**.

### Google Meet

Google Meet books meetings through a connected Google Calendar. The Google steps need the Administrator (System Manager) account.

1. Open **Integrations → Services**. Under **Google API**, turn on **Enable** and enter the **Client ID** and **Client Secret** of your Google Cloud OAuth client. Save.
2. Open **Integrations → Google Calendar**, click **New**, enter a **Calendar Name** and **User**, and keep **Push to Google Calendar** on. Save, then click **Authorize Google Calendar Access** and sign in to Google.
3. Open **Integrations → Google Meet**, click **New**, enter an **Account Name**, choose the **Member** (evaluator) and the **Google Calendar**, and save.

## Step 2: Link the account to the batch

1. Open the batch and go to its **Settings** tab.
2. In the **Conferencing** section, choose a **Conferencing Provider** (Zoom or Google Meet).
3. Choose the matching **Zoom Account** or **Google Meet Account**.
4. Click **Save**.

Until this is done, the **Classes** tab shows a "No conferencing account" warning and you cannot add classes.

## Step 3: Schedule the class

1. Open the batch's **Classes** tab.
2. Click **Add**.
3. In **Create a Live Class**, fill in:
   - **Title** and **Description**
   - **Date** and **Time** (must be in the future)
   - **Timezone**
   - **Duration (in minutes)**
   - **Auto Recording** (Zoom only): No Recording, Local or Cloud
4. Click **Save**.

The class appears as a card on the **Classes** tab. Enrolled students click **Join** when it is time. Instructors can click a class card that has attendees to see who attended.

See also [Create a batch](/docs/create-a-batch).
