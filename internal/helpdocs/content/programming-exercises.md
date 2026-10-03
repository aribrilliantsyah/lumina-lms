# Programming exercises

Programming exercises let learners write code in the browser and check it against test cases. Lumina supports **Python** and **JavaScript**. The code does not run inside Lumina itself. It runs on a separate code runner service that you connect.

## Before you start: connect a code runner

Without a code runner, learners can open an exercise but cannot run it. They see "No code runner is configured."

1. Set up a LiveCode-compatible code runner service, or get its address from your server administrator.
2. In Lumina, click your name at the bottom of the sidebar and choose **Settings**.
3. Under **Integrations**, open **Services**.
4. Enter the runner's address in **Livecode URL**, for example `https://code.example.com`.
5. Click **Save**.

Lumina loads the runner's script from that address. If the address is wrong or the service is down, learners see "The code runner could not be loaded, so this exercise cannot be run."

## Create an exercise

1. Click **Programming Exercises** in the sidebar.
2. Click **Create**. The **New Programming Exercise** page opens.
3. Enter a **Title** and choose the **Language** (Python or JavaScript).
4. Write the **Problem Statement**: what the program should do and the input and output format.
5. Optionally add **Starter Code** to prefill the learner's editor. Leave it empty to use the language default, which already reads the input for the learner.
6. Under **Test Cases**, add rows with an **Input** and the **Expected Output**. Tick **Hidden** for cases learners should not see. Hidden cases still count towards the result.
7. The exercise saves as you work (**Saved** / **Not saved** in the header). Click **Preview** to try it as a learner.

Each test case's input is passed to the program on standard input, and its printed output is compared with the expected output.

## Add it to a lesson or batch

- **Lesson**: in the lesson editor, add a **Programming Exercise** block and pick it in **Select a Programming Exercise**. See [Add a lesson](/docs/add-a-lesson).
- **Batch**: in the batch's **Settings** tab, click **Add** under **Assessments**, choose the type **Programming Exercise** and pick it. See [Create a batch](/docs/create-a-batch).

## What learners do

Learners read the **Problem**, write their code and click **Run code**. The **Test cases** panel shows how many passed (for example "3 of 4 passed") and the **Console** shows output. Each run is saved as a submission with the status **Passed** or **Failed**. **Reset** restores the starter code.

## Review submissions

Click **Submissions** on an exercise, or open **Programming Exercises → Submissions**, to see each learner's code and status.
